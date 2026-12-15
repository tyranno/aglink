package main

import (
	"os/exec"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The new-mail popup is a small always-on-top window in the bottom-right
// corner, just above the taskbar/tray. Windows toasts get swallowed by Focus
// Assist or per-app notification settings, so this one is drawn by the app
// itself and always shows. Its page ("/?mailnotify", MailPopup.svelte) fades
// itself out and asks to be hidden through "mail:hide"; a click on it opens
// Outlook through "mail:open".

const (
	mailPopupW, mailPopupH = 400, 100
)

var (
	mailPopupMu  sync.Mutex
	mailPopupWin *application.WebviewWindow
	mailPopupApp *application.App
)

func setupMailPopup(app *application.App) {
	mailPopupMu.Lock()
	mailPopupApp = app
	mailPopupWin = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "mailnotify",
		Title:            "aglink 새 메일",
		Width:            mailPopupW,
		Height:           mailPopupH,
		Frameless:        true,
		AlwaysOnTop:      true,
		DisableResize:    true,
		Hidden:           true,
		BackgroundColour: application.NewRGB(30, 34, 48),
		URL:              "/?mailnotify",
		Windows:          application.WindowsWindow{HiddenOnTaskbar: true},
	})
	mailPopupMu.Unlock()
	app.Event.On("mail:hide", func(*application.CustomEvent) {
		mailPopupMu.Lock()
		defer mailPopupMu.Unlock()
		mailPopupWin.Hide()
	})
	app.Event.On("mail:open", func(*application.CustomEvent) {
		mailPopupMu.Lock()
		mailPopupWin.Hide()
		mailPopupMu.Unlock()
		_ = exec.Command(mailOutlookExe).Start()
	})
}

// showMailPopup raises the popup; reports false when the app (and so the
// window) is not up, e.g. a command-line run, so the caller can fall back.
func showMailPopup(title string, lines []string) bool {
	mailPopupMu.Lock()
	defer mailPopupMu.Unlock()
	if mailPopupWin == nil {
		return false
	}
	if x, y, ok := corner(mailPopupApp); ok {
		if voiceIndicator.shown { // keep clear of the voice pill
			y -= indicatorH + replyGap
		}
		mailPopupWin.SetPosition(x-mailPopupW, y-mailPopupH)
	}
	mailPopupWin.Show()
	mailPopupApp.Event.Emit("mail:show", map[string]any{"title": title, "lines": lines})
	return true
}
