package main

import (
	"fmt"
	"os/exec"
	"strings"
)

// mailToastText builds the toast: one "sender — subject" line per mail (the
// newest two), with the remainder counted in the title.
func mailToastText(total int, shown []mailRecent) (string, []string) {
	title := fmt.Sprintf("📧 새 메일 %d건", total)
	var lines []string
	for i, m := range shown {
		if i == 2 {
			break
		}
		lines = append(lines, strings.TrimSpace(m.From)+" — "+m.Subject)
	}
	if total > len(lines) {
		title += fmt.Sprintf(" (외 %d건)", total-len(lines))
	}
	return title, lines
}

// OpenOutlook starts Outlook (normally kept closed) when a mail in the badge list is clicked.
func (c *ControlService) OpenOutlook() error {
	cmd := exec.Command(mailOutlookExe)
	hideConsole(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
