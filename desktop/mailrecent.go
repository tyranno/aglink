package main

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

const mailListLimit = 5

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
func listRecentMail() ([]mailListItem, error) {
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
	all, err := c.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("uid search: %w", err)
	}
	uids := all.AllUIDs()
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	if len(uids) > mailListLimit {
		uids = uids[len(uids)-mailListLimit:]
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
	items, err := listRecentMail()
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(items)
	return string(b), err
}
