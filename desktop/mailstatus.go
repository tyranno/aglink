package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// mailTaskName is the Task Scheduler entry that runs ecount-notify -toast.
const mailTaskName = "aglink mail toast"

// mailTaskQuery prints "<last run unix seconds> <last result>" for the task,
// or "none" when it is not registered.
const mailTaskQuery = `$ErrorActionPreference='Stop'; try { $i = Get-ScheduledTaskInfo -TaskName '` + mailTaskName + `'; "{0} {1}" -f ([DateTimeOffset]$i.LastRunTime).ToUnixTimeSeconds(), $i.LastTaskResult } catch { 'none' }`

type mailRecent struct {
	UID     int64  `json:"uid"`
	From    string `json:"from"`
	Subject string `json:"subject"`
	At      string `json:"at"`
}

// mailStatusReply is what the header badge shows. The checker only rewrites its
// status file when something changes, so "is it still running" comes from Task
// Scheduler's last run time rather than from the file.
type mailStatusReply struct {
	Registered bool         `json:"registered"`
	LastRun    int64        `json:"lastRun"`    // unix seconds, 0 = never
	LastResult int64        `json:"lastResult"` // 0 = success
	OK         bool         `json:"ok"`
	Error      string       `json:"error,omitempty"`
	Recent     []mailRecent `json:"recent"`
}

var (
	mailStatusMu     sync.Mutex
	mailStatusCached mailStatusReply
	mailStatusAt     time.Time
)

// GetMailStatus reports whether the IMAP new-mail checker is running and the
// last few mails it saw, as a JSON string. Cached for a minute so a re-render
// does not spawn PowerShell again.
func (c *ControlService) GetMailStatus() (string, error) {
	mailStatusMu.Lock()
	defer mailStatusMu.Unlock()
	if time.Since(mailStatusAt) > time.Minute {
		mailStatusCached = readMailStatus()
		mailStatusAt = time.Now()
	}
	b, err := json.Marshal(mailStatusCached)
	return string(b), err
}

func readMailStatus() mailStatusReply {
	r := mailStatusReply{Recent: []mailRecent{}}
	if dir, err := dataDir(); err == nil {
		if b, err := os.ReadFile(filepath.Join(dir, "state", "mail_status.json")); err == nil {
			var f struct {
				OK     bool         `json:"ok"`
				Error  string       `json:"error"`
				Recent []mailRecent `json:"recent"`
			}
			if json.Unmarshal(b, &f) == nil {
				r.OK, r.Error = f.OK, f.Error
				if f.Recent != nil {
					r.Recent = f.Recent
				}
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", mailTaskQuery)
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return r
	}
	fields := strings.Fields(string(out))
	if len(fields) == 2 {
		r.Registered = true
		r.LastRun, _ = strconv.ParseInt(fields[0], 10, 64)
		r.LastResult, _ = strconv.ParseInt(fields[1], 10, 64)
		if r.LastRun < 0 { // never run: DateTime min value
			r.LastRun = 0
		}
	}
	return r
}
