package main

import (
	"encoding/json"
	"os"
)

type mailRecent struct {
	UID     int64  `json:"uid"`
	From    string `json:"from"`
	Subject string `json:"subject"`
	At      string `json:"at"`
}

// mailStatusReply is what the header badge shows. Since the checker runs inside
// this app, lastRun is the time of its own last attempt.
type mailStatusReply struct {
	Registered bool         `json:"registered"` // credentials file present
	LastRun    int64        `json:"lastRun"`    // unix seconds, 0 = not yet
	LastResult int64        `json:"lastResult"` // 0 = success
	OK         bool         `json:"ok"`
	Error      string       `json:"error,omitempty"`
	Recent     []mailRecent `json:"recent"`
	// Set only by CheckMailNow: mails that run found, and why it failed.
	NewMail    int    `json:"newMail,omitempty"`
	CheckError string `json:"checkError,omitempty"`
}

func currentMailStatus() mailStatusReply {
	r := mailStatusReply{Recent: []mailRecent{}}
	if p, err := mailFiles(); err == nil {
		_, err := os.Stat(p.netrc)
		r.Registered = err == nil
	}
	mailStateMu.Lock()
	defer mailStateMu.Unlock()
	loadMailStateLocked()
	r.OK, r.Error = mailState.ok, mailState.err
	if !mailState.lastRun.IsZero() {
		r.LastRun = mailState.lastRun.Unix()
		if !mailState.ok {
			r.LastResult = 1
		}
	} else {
		r.OK = true // nothing has failed yet
	}
	r.Recent = append(r.Recent, mailState.recent...)
	return r
}

// GetMailStatus reports whether the built-in IMAP new-mail checker is running
// and the last few mails it saw, as a JSON string.
func (c *ControlService) GetMailStatus() (string, error) {
	b, err := json.Marshal(currentMailStatus())
	return string(b), err
}

// CheckMailNow checks for new mail right now (the badge click). A new mail
// raises the usual toast and moves the same watermark the timer uses. Returns
// the refreshed status as JSON with how many new mails that check found.
func (c *ControlService) CheckMailNow() (string, error) {
	res, err := checkMailOnce()
	r := currentMailStatus()
	if err != nil {
		r.CheckError = err.Error()
	} else {
		r.NewMail = res.Total
	}
	b, merr := json.Marshal(r)
	return string(b), merr
}
