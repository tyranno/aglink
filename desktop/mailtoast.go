package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"unicode/utf16"
)

const mailOutlookExe = `C:\Program Files\Microsoft Office\root\Office16\OUTLOOK.EXE`

func mailXMLEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}

// showMailToast shows the app's own popup (always visible), else a Windows toast.
func showMailToast(title string, lines ...string) error {
	if showMailPopup(title, lines) {
		return nil
	}
	return showWindowsMailToast(title, lines...)
}

// showWindowsMailToast raises a Windows toast through PowerShell's WinRT
// bridge; clicking it launches Outlook (protocol activation with a file URI).
func showWindowsMailToast(title string, lines ...string) error {
	uri := "file:///" + strings.ReplaceAll(strings.ReplaceAll(mailOutlookExe, `\`, "/"), " ", "%20")
	var texts strings.Builder
	for _, l := range lines { // ToastGeneric shows the title plus two body lines
		texts.WriteString("<text>" + mailXMLEsc(l) + "</text>")
	}
	xml := fmt.Sprintf(`<toast activationType="protocol" launch="%s"><visual><binding template="ToastGeneric"><text>%s</text>%s</binding></visual></toast>`,
		mailXMLEsc(uri), mailXMLEsc(title), texts.String())
	ps := fmt.Sprintf(`$ErrorActionPreference='Stop'
[void][Windows.UI.Notifications.ToastNotificationManager,Windows.UI.Notifications,ContentType=WindowsRuntime]
[void][Windows.Data.Xml.Dom.XmlDocument,Windows.Data.Xml.Dom.XmlDocument,ContentType=WindowsRuntime]
$d=New-Object Windows.Data.Xml.Dom.XmlDocument
$d.LoadXml('%s')
$id='{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($id).Show([Windows.UI.Notifications.ToastNotification]::new($d))`,
		strings.ReplaceAll(xml, "'", "''"))
	u := utf16.Encode([]rune(ps))
	b := make([]byte, 0, len(u)*2)
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	hideConsole(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("toast: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// readMailNetrc extracts the login/password for a machine from a netrc file.
func readMailNetrc(path, machine string) (user, pass string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	fields := strings.Fields(string(data))
	var curMachine, curLogin, curPass string
	var found bool
	flush := func() {
		if curMachine == machine && curLogin != "" {
			user, pass, found = curLogin, curPass, true
		}
	}
	for i := 0; i < len(fields); i++ {
		next := func() string {
			if i+1 < len(fields) {
				i++
				return fields[i]
			}
			return ""
		}
		switch fields[i] {
		case "machine":
			flush()
			curMachine, curLogin, curPass = next(), "", ""
		case "login":
			curLogin = next()
		case "password":
			curPass = next()
		}
	}
	flush()
	if !found {
		return "", "", fmt.Errorf("no netrc entry for machine %q", machine)
	}
	return user, pass, nil
}
