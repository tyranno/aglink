package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// The badge dropdown shows the newest mailListLimit; a days-based read (the morning
// briefing) is capped at mailDaysLimit instead.
const (
	mailListLimit = 5
	mailDaysLimit = 100
)

type mailListItem struct {
	UID     int64  `json:"uid"`
	From    string `json:"from"`
	Subject string `json:"subject"`
	At      string `json:"at"` // server arrival time, RFC 3339
	Seen    bool   `json:"seen"`
}

// listRecentMail returns the newest mailListLimit mails in the inbox, read or
// not, newest first. It never marks anything as seen and leaves the new-mail
// watermark alone.
func listRecentMail(days int, unreadOnly bool) ([]mailListItem, error) {
	p, err := mailFiles()
	if err != nil {
		return nil, err
	}
	user, pass, err := readMailNetrc(p.netrc, mailHost)
	if err != nil {
		return nil, err
	}
	c, err := imapclient.DialTLS(fmt.Sprintf("%s:%d", mailHost, mailPort), &imapclient.Options{
		Dialer: &net.Dialer{Timeout: 20 * time.Second},
	})
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}
	defer c.Close()
	defer time.AfterFunc(mailCheckLimit, func() { _ = c.Close() }).Stop()

	if err := c.Login(user, pass).Wait(); err != nil {
		return nil, fmt.Errorf("login: %w", err)
	}
	if _, err := c.Select(mailBox, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return nil, fmt.Errorf("select %s: %w", mailBox, err)
	}
	crit := &imap.SearchCriteria{}
	if days > 0 {
		crit.Since = time.Now().AddDate(0, 0, -days)
	}
	if unreadOnly {
		crit.NotFlag = []imap.Flag{imap.FlagSeen}
	}
	all, err := c.UIDSearch(crit, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("uid search: %w", err)
	}
	uids := all.AllUIDs()
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	if limit := mailListLimit; days > 0 {
		limit = mailDaysLimit
		if len(uids) > limit {
			uids = uids[len(uids)-limit:]
		}
	} else if len(uids) > limit {
		uids = uids[len(uids)-limit:]
	}
	if len(uids) == 0 {
		return []mailListItem{}, nil
	}
	var set imap.UIDSet
	set.AddNum(uids...)
	section := &imap.FetchItemBodySection{Peek: true}
	bufs, err := c.Fetch(set, &imap.FetchOptions{
		UID:          true,
		Flags:        true,
		InternalDate: true,
		BodySection:  []*imap.FetchItemBodySection{section},
	}).Collect()
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	items := make([]mailListItem, 0, len(bufs))
	for _, b := range bufs {
		from, subject := parseMailHeader(b.FindBodySection(section))
		it := mailListItem{UID: int64(b.UID), From: from, Subject: subject, At: b.InternalDate.Format(time.RFC3339)}
		for _, f := range b.Flags {
			if f == imap.FlagSeen {
				it.Seen = true
			}
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].UID > items[j].UID })
	return items, nil
}

// ListRecentMail backs the badge dropdown: the latest inbox mails as JSON.
func (c *ControlService) ListRecentMail() (string, error) {
	items, err := listRecentMail(0, false)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(items)
	return string(b), err
}

// runMailListCLI handles `aglink-desktop --mail-list [--days N] [--unread] [--out FILE]`
// for the morning briefing: it writes the mails of the last N days (default 3) as JSON
// and exits without starting the UI. The exe is a GUI binary with no console, so the
// result goes to a file (default <data>/state/mail_list.json) and the exit code says
// whether it worked.
func runMailListCLI(args []string) bool {
	if !slices.Contains(args, "--mail-list") {
		return false
	}
	days, unread, out := 3, false, ""
	for i, a := range args {
		switch a {
		case "--days":
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 {
					days = n
				}
			}
		case "--unread":
			unread = true
		case "--out":
			if i+1 < len(args) {
				out = args[i+1]
			}
		}
	}
	if out == "" {
		if dir, err := dataDir(); err == nil {
			out = filepath.Join(dir, "state", "mail_list.json")
		}
	}
	items, err := listRecentMail(days, unread)
	reply := map[string]any{"days": days, "unreadOnly": unread, "mails": items}
	if err != nil {
		reply["error"] = err.Error()
	}
	b, _ := json.MarshalIndent(reply, "", "  ")
	if out != "" {
		_ = os.WriteFile(out, b, 0o600)
	}
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
	return true
}
