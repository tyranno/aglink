package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	_ "github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
)

// The IMAP new-mail checker, built into the desktop app. It replaces the
// separate ecount-notify.exe + "aglink mail toast" scheduled task: the app
// checks every mailCheckEvery, and the header badge can check on demand. It
// reads the same credentials file and keeps the same watermark / status files
// as the old tool, so switching over loses nothing.

const (
	mailHost       = "wmbox2.ecount.com"
	mailPort       = 993
	mailBox        = "INBOX"
	mailFetchLimit = 10
	mailKeepRecent = 5
	mailCheckEvery = 5 * time.Minute
	mailCheckLimit = 60 * time.Second
)

var (
	// mailCheckMu serializes checks: the timer and a badge click must not both
	// read the watermark and toast the same mail twice.
	mailCheckMu sync.Mutex

	mailStateMu sync.Mutex
	mailState   struct {
		lastRun time.Time
		ok      bool
		err     string
		recent  []mailRecent
		loaded  bool
	}
)

type mailPaths struct{ netrc, watermark, status string }

func mailFiles() (mailPaths, error) {
	dir, err := dataDir()
	if err != nil {
		return mailPaths{}, err
	}
	return mailPaths{
		netrc:     filepath.Join(dir, "secrets", "ecount.netrc"),
		watermark: filepath.Join(dir, "state", "mail_toast_lastuid.txt"),
		status:    filepath.Join(dir, "state", "mail_status.json"),
	}, nil
}

// mailCheckResult is what one check found.
type mailCheckResult struct {
	Total int // new mails since the watermark
	Shown []mailRecent
}

// checkMailOnce connects, finds unseen mail newer than the watermark, raises a
// toast for it and updates the state. The first run only records a baseline.
func checkMailOnce() (res mailCheckResult, err error) {
	mailCheckMu.Lock()
	defer mailCheckMu.Unlock()
	defer func() { recordMailRun(res.Shown, err) }()

	p, err := mailFiles()
	if err != nil {
		return res, err
	}
	user, pass, err := readMailNetrc(p.netrc, mailHost)
	if err != nil {
		return res, err
	}

	c, err := imapclient.DialTLS(fmt.Sprintf("%s:%d", mailHost, mailPort), &imapclient.Options{
		Dialer: &net.Dialer{Timeout: 20 * time.Second},
	})
	if err != nil {
		return res, fmt.Errorf("dial: %w", err)
	}
	defer c.Close()
	// Close unblocks any call stuck on a dead connection.
	defer time.AfterFunc(mailCheckLimit, func() { _ = c.Close() }).Stop()

	if err := c.Login(user, pass).Wait(); err != nil {
		return res, fmt.Errorf("login: %w", err)
	}
	if _, err := c.Select(mailBox, nil).Wait(); err != nil {
		return res, fmt.Errorf("select %s: %w", mailBox, err)
	}

	all, err := c.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
	if err != nil {
		return res, fmt.Errorf("uid search all: %w", err)
	}
	var maxUID imap.UID
	for _, u := range all.AllUIDs() {
		if u > maxUID {
			maxUID = u
		}
	}
	if maxUID == 0 {
		return res, nil // empty or failed search: leave the watermark alone
	}

	last := readMailWatermark(p.watermark)
	if last == 0 { // first run: baseline only, do not report the whole mailbox
		writeMailWatermark(p.watermark, uint32(maxUID))
		return res, nil
	}

	unseen, err := c.UIDSearch(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}}, nil).Wait()
	if err != nil {
		return res, fmt.Errorf("uid search unseen: %w", err)
	}
	var fresh []imap.UID
	for _, u := range unseen.AllUIDs() {
		if uint32(u) > last {
			fresh = append(fresh, u)
		}
	}
	if len(fresh) == 0 {
		writeMailWatermark(p.watermark, uint32(maxUID))
		return res, nil
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i] < fresh[j] })
	res.Total = len(fresh)

	// Header and body of the newest few only, so a burst does not hammer the server.
	fetch := fresh
	if len(fetch) > mailFetchLimit {
		fetch = fetch[len(fetch)-mailFetchLimit:]
	}
	var set imap.UIDSet
	set.AddNum(fetch...)
	section := &imap.FetchItemBodySection{Peek: true} // never mark mail as seen
	bufs, err := c.Fetch(set, &imap.FetchOptions{
		UID:         true,
		BodySection: []*imap.FetchItemBodySection{section},
	}).Collect()
	if err != nil {
		return res, fmt.Errorf("fetch: %w", err)
	}
	byUID := make(map[imap.UID]*imapclient.FetchMessageBuffer, len(bufs))
	for _, b := range bufs {
		byUID[b.UID] = b
	}
	now := time.Now().Format(time.RFC3339)
	for i := len(fetch) - 1; i >= 0; i-- { // newest first
		b, ok := byUID[fetch[i]]
		if !ok {
			continue
		}
		from, subject := parseMailHeader(b.FindBodySection(section))
		res.Shown = append(res.Shown, mailRecent{UID: int64(fetch[i]), From: from, Subject: subject, At: now})
	}

	writeMailWatermark(p.watermark, uint32(maxUID))
	if len(res.Shown) > 0 {
		title := fmt.Sprintf("📧 새 메일 %d건", res.Total)
		body := res.Shown[0].From + "\n" + res.Shown[0].Subject
		if res.Total > 1 {
			body += fmt.Sprintf("\n(외 %d건)", res.Total-1)
		}
		if terr := showMailToast(title, body); terr != nil {
			fmt.Fprintln(os.Stderr, "mail toast:", terr)
		}
	}
	return res, nil
}

// parseMailHeader extracts From and Subject from a raw RFC 822 message.
func parseMailHeader(raw []byte) (from, subject string) {
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return "", ""
	}
	defer mr.Close()
	from, _ = mr.Header.Text("From")
	subject, _ = mr.Header.Subject()
	return from, subject
}

func readMailWatermark(path string) uint32 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func writeMailWatermark(path string, uid uint32) {
	if readMailWatermark(path) == uid {
		return // unchanged: skip the disk write
	}
	_ = os.WriteFile(path, []byte(strconv.FormatUint(uint64(uid), 10)+"\n"), 0o600)
}

type mailStatusFile struct {
	OK     bool         `json:"ok"`
	Error  string       `json:"error,omitempty"`
	Recent []mailRecent `json:"recent"`
}

// recordMailRun updates the in-memory state after every check and rewrites the
// status file only when its content changed (a quiet mailbox costs no writes).
func recordMailRun(found []mailRecent, runErr error) {
	mailStateMu.Lock()
	defer mailStateMu.Unlock()
	loadMailStateLocked()

	old := mailStatusFile{OK: mailState.ok, Error: mailState.err, Recent: mailState.recent}
	mailState.lastRun = time.Now()
	mailState.ok = runErr == nil
	mailState.err = ""
	if runErr != nil {
		mailState.err = runErr.Error()
	}
	if len(found) > 0 {
		mailState.recent = append(append([]mailRecent{}, found...), mailState.recent...)
		if len(mailState.recent) > mailKeepRecent {
			mailState.recent = mailState.recent[:mailKeepRecent]
		}
	}

	cur := mailStatusFile{OK: mailState.ok, Error: mailState.err, Recent: mailState.recent}
	nb, _ := json.Marshal(cur)
	ob, _ := json.Marshal(old)
	if bytes.Equal(nb, ob) {
		return
	}
	if p, err := mailFiles(); err == nil {
		_ = os.WriteFile(p.status, nb, 0o600)
	}
}

// loadMailStateLocked reads the status file once so the recent list survives a
// restart. Caller holds mailStateMu.
func loadMailStateLocked() {
	if mailState.loaded {
		return
	}
	mailState.loaded = true
	mailState.recent = []mailRecent{}
	p, err := mailFiles()
	if err != nil {
		return
	}
	if b, err := os.ReadFile(p.status); err == nil {
		var f mailStatusFile
		if json.Unmarshal(b, &f) == nil {
			mailState.ok, mailState.err = f.OK, f.Error
			if f.Recent != nil {
				mailState.recent = f.Recent
			}
		}
	}
}

// startMailWatcher checks for new mail now and then every mailCheckEvery for
// as long as the app runs. Does nothing when no credentials file exists.
func startMailWatcher() {
	p, err := mailFiles()
	if err != nil {
		return
	}
	if _, err := os.Stat(p.netrc); err != nil {
		return
	}
	go func() {
		for {
			_, _ = checkMailOnce()
			time.Sleep(mailCheckEvery)
		}
	}()
}
