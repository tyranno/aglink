//go:build windows

package main

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Real-user-input watcher.
//
// Before this, the ONLY signal we had that a user might collide with our
// synthetic input was ensureControlNotice's blind pause on every new control
// "session" (first input, or after an 8s idle gap) — regardless of whether
// anyone was actually at the keyboard. In an LLM-driven flow, tool calls are
// almost always spaced further apart than that gap (thinking + generation
// time between turns), so nearly every click/type/key call paid the full
// toast+lead-delay tax even when the user had stepped away entirely. That
// fixed tax, repeated across a multi-step flow (e.g. composing an email), is
// what shows up to the user as a very long wait.
//
// A WH_MOUSE_LL/WH_KEYBOARD_LL hook gives us ground truth instead of a blind
// wait: every SendInput event we generate is tagged with syntheticInputTag in
// dwExtraInfo (see mouseEvent/keyEvent in screen_input_windows.go), so the
// hook can tell our own synthetic events apart from genuine user-generated
// ones and timestamp the most recent real one. beginSyntheticInput and
// ensureControlNotice (screen_notify_windows.go) use that timestamp to:
//   - skip the blind lead-delay when no one has touched the mouse/keyboard
//     recently (nothing to warn about — the dominant latency fix), and
//   - yield control back to the user when they ARE active right now, pausing
//     automation until they go quiet instead of racing their input.
//
// The hook only observes: it always calls CallNextHookEx and never blocks or
// swallows an event. It is NOT free, though: Windows holds every mouse move
// and key press system-wide until the hook callback returns, and a Go callback
// has to re-enter the Go runtime first, so any GC / scheduler pause in this
// process becomes an input stall in every other program. Found live
// 2026-12-15 ("CPU는 여유 있는데 창 드래그가 튀고 타이핑이 끊긴다"): with the
// hook installed injected-key latency spiked to 75-180ms several times per
// 10s; killing aglink-screen dropped it to <3ms. The hook used to be installed
// on first use and kept for the life of the (long-lived) process, so one click
// early in the day taxed all input until the process exited.
//
// So the hook is now held only while it is needed: beginSyntheticInput
// acquires it (and renews it on every control op), and it is removed after
// userWatchIdleTimeout without a control op. recordWorkflow pins it for the
// whole recording. Real input that happens while the hook is off is recovered
// from GetLastInputInfo when the hook is re-acquired (see
// seedRealInputFromLastInputInfo), so the "user is active right now → yield"
// and "user is away → skip the lead delay" decisions keep working.

var (
	modUser32Watch = windows.NewLazySystemDLL("user32.dll")

	procSetWindowsHookExW   = modUser32Watch.NewProc("SetWindowsHookExW")
	procCallNextHookEx      = modUser32Watch.NewProc("CallNextHookEx")
	procUnhookWindowsHookEx = modUser32Watch.NewProc("UnhookWindowsHookEx")
	procPostThreadMessageW  = modUser32Watch.NewProc("PostThreadMessageW")
	procGetLastInputInfoW   = modUser32Watch.NewProc("GetLastInputInfo")
	procGetTickCountW       = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount")
)

const (
	whMouseLL    = 14
	whKeyboardLL = 13
	wmQuitWatch  = 0x0012
)

// userWatchIdleTimeout is how long the hooks stay installed after the last
// control op. Long enough to cover the gaps inside one multi-step flow, short
// enough that the user's own typing between turns is not routed through us.
var userWatchIdleTimeout = 20 * time.Second

// msllHookStruct mirrors Win32's MSLLHOOKSTRUCT.
type msllHookStruct struct {
	Pt          struct{ X, Y int32 }
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

// kbdllHookStruct mirrors Win32's KBDLLHOOKSTRUCT.
type kbdllHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

// lastRealUserInputNano is updated from the hook callbacks every time a mouse
// or keyboard event arrives WITHOUT our syntheticInputTag — i.e. a genuine
// user action, not one of our own SendInput calls.
var lastRealUserInputNano atomic.Int64

// userWatcherOK reports whether the low-level hooks are installed right now.
// The lead-delay skip in ensureControlNotice only applies when this is true —
// if hook installation ever fails (hook quota, locked-down session, ...) we
// fall back to the old always-pause-on-session-start behavior rather than
// silently disabling the safety warning.
var userWatcherOK atomic.Bool

// Hook lifetime state, guarded by watchMu.
var (
	watchMu       sync.Mutex
	watchThreadID uint32      // OS thread pumping the hooks; 0 = not installed
	watchPins     int         // recordings holding the hooks regardless of idle
	watchLastUse  time.Time   // last acquire; idle timeout counts from here
	watchTimer    *time.Timer // pending idle check, nil when none
)

// installUserInputWatcher makes sure the low-level hooks are installed and
// restarts the idle countdown. Called by every control op (beginSyntheticInput);
// cheap when the hooks are already up. A package var so tests can stub it out
// and avoid installing a real global hook.
var installUserInputWatcher = func() {
	watchMu.Lock()
	defer watchMu.Unlock()
	watchLastUse = time.Now()
	ensureWatcherLocked()
}

// pinUserInputWatcher installs the hooks and keeps them installed until the
// returned release func is called, however long that takes (a recording).
func pinUserInputWatcher() (release func()) {
	watchMu.Lock()
	watchPins++
	watchLastUse = time.Now()
	ensureWatcherLocked()
	watchMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			watchMu.Lock()
			watchPins--
			watchLastUse = time.Now()
			scheduleIdleCheckLocked(userWatchIdleTimeout)
			watchMu.Unlock()
		})
	}
}

// ensureWatcherLocked starts the hook thread if it is not running and arms the
// idle check. Waits (bounded) for the hooks to be installed so the caller's
// very next userWatcherOK / hasObservedRealInput check sees the real state.
func ensureWatcherLocked() {
	if watchThreadID == 0 {
		seedRealInputFromLastInputInfo()
		ready := make(chan uint32, 1)
		go runUserInputWatcher(ready)
		select {
		case tid := <-ready:
			watchThreadID = tid // 0 if both hooks failed
		case <-time.After(time.Second):
			// Too slow to report: don't leave an untracked hook behind.
			go func() {
				if tid := <-ready; tid != 0 {
					procPostThreadMessageW.Call(uintptr(tid), wmQuitWatch, 0, 0)
					watchMu.Lock()
					if watchThreadID == 0 {
						userWatcherOK.Store(false)
					}
					watchMu.Unlock()
				}
			}()
		}
	}
	scheduleIdleCheckLocked(userWatchIdleTimeout)
}

func scheduleIdleCheckLocked(after time.Duration) {
	if watchThreadID == 0 {
		return
	}
	if watchTimer != nil {
		watchTimer.Stop()
	}
	watchTimer = time.AfterFunc(after, idleCheck)
}

// idleCheck removes the hooks once nothing has needed them for
// userWatchIdleTimeout and no recording holds them.
func idleCheck() {
	watchMu.Lock()
	defer watchMu.Unlock()
	watchTimer = nil
	if watchThreadID == 0 || watchPins > 0 {
		return
	}
	if left := userWatchIdleTimeout - time.Since(watchLastUse); left > 0 {
		scheduleIdleCheckLocked(left)
		return
	}
	stopWatcherLocked()
}

// stopWatcherLocked asks the hook thread to quit; its deferred cleanup
// unhooks. lastRealUserInputNano is kept: it is still the last real input we
// saw, and seedRealInputFromLastInputInfo fills in anything newer on re-install.
func stopWatcherLocked() {
	if watchThreadID == 0 {
		return
	}
	procPostThreadMessageW.Call(uintptr(watchThreadID), wmQuitWatch, 0, 0)
	watchThreadID = 0
	userWatcherOK.Store(false)
}

// seedRealInputFromLastInputInfo recovers real user input that happened while
// the hooks were not installed. GetLastInputInfo reports the latest input of
// any kind, including our own SendInput, so it only counts as the user's when
// it is clearly later than our last synthetic input.
func seedRealInputFromLastInputInfo() {
	if procGetLastInputInfoW.Find() != nil || procGetTickCountW.Find() != nil {
		return
	}
	li := struct{ cbSize, dwTime uint32 }{cbSize: 8}
	if r, _, _ := procGetLastInputInfoW.Call(uintptr(unsafe.Pointer(&li))); r == 0 {
		return
	}
	now, _, _ := procGetTickCountW.Call()
	ago := time.Duration(uint32(now)-li.dwTime) * time.Millisecond // wrap-safe
	at := time.Now().Add(-ago).UnixNano()
	const ownInputSlack = int64(200 * time.Millisecond)
	if syn := lastSyntheticInput.Load(); syn != 0 && at <= syn+ownInputSlack {
		return // the latest input was (probably) ours
	}
	if at > lastRealUserInputNano.Load() {
		lastRealUserInputNano.Store(at)
	}
}

// runUserInputWatcher installs the hooks on a dedicated, OS-thread-locked
// goroutine with its own message pump (WH_*_LL hooks are delivered only to the
// installing thread, and only while it pumps). Reports the thread id on ready
// (0 if no hook could be installed) and exits when stopWatcherLocked posts
// WM_QUIT.
func runUserInputWatcher(ready chan<- uint32) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mouseHook, _, _ := procSetWindowsHookExW.Call(
		uintptr(whMouseLL),
		syscall.NewCallback(lowLevelMouseProc),
		0, 0,
	)
	kbdHook, _, _ := procSetWindowsHookExW.Call(
		uintptr(whKeyboardLL),
		syscall.NewCallback(lowLevelKeyboardProc),
		0, 0,
	)
	if mouseHook == 0 && kbdHook == 0 {
		ready <- 0 // both failed; nothing to pump, userWatcherOK stays false
		return
	}
	defer func() {
		if mouseHook != 0 {
			procUnhookWindowsHookEx.Call(mouseHook)
		}
		if kbdHook != 0 {
			procUnhookWindowsHookEx.Call(kbdHook)
		}
	}()
	tid, _, _ := procGetCurrentThreadID.Call()
	userWatcherOK.Store(true)
	ready <- uint32(tid)

	// Reuses the same GetMessage/Translate/Dispatch triplet as the notice
	// overlay's message loop. GetMessage returns 0 on WM_QUIT.
	var msg msgStruct
	for {
		r, _, _ := procGetMessageN.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessageN.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageN.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// lowLevelMouseProc observes every mouse event system-wide. nCode < 0 means
// "not ours to inspect" per MSDN — pass it straight through.
//
// nCode and lParam are declared as uintptr/unsafe.Pointer (word-sized), not
// int32/typed-pointer, because syscall.NewCallback's trampoline marshals every
// argument as a full machine word regardless of the Win32 prototype's real
// type (the same reason noticeWndProc below takes uintptr for msg, a UINT) —
// a smaller Go type here would panic at NewCallback time. Receiving lParam
// already as unsafe.Pointer (rather than uintptr) also means the struct cast
// below is a pointer-to-pointer conversion, not a uintptr->Pointer one.
func lowLevelMouseProc(nCode, wParam uintptr, lParam unsafe.Pointer) uintptr {
	if int32(nCode) >= 0 && lParam != nil {
		h := (*msllHookStruct)(lParam)
		if h.DwExtraInfo != syntheticInputTag {
			lastRealUserInputNano.Store(time.Now().UnixNano())
			recordMouseFromHook(wParam, h)
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, nCode, wParam, uintptr(lParam))
	return r
}

// lowLevelKeyboardProc observes every keyboard event system-wide, mirroring
// lowLevelMouseProc (see its comment for why the parameter types are this way).
func lowLevelKeyboardProc(nCode, wParam uintptr, lParam unsafe.Pointer) uintptr {
	if int32(nCode) >= 0 && lParam != nil {
		h := (*kbdllHookStruct)(lParam)
		if h.DwExtraInfo != syntheticInputTag {
			lastRealUserInputNano.Store(time.Now().UnixNano())
			recordKeyFromHook(wParam, h)
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, nCode, wParam, uintptr(lParam))
	return r
}

// hasObservedRealInput reports whether the hook has ever seen a genuine
// (non-synthetic) mouse/keyboard event since this process started. Callers
// must check this BEFORE trusting msSinceRealUserInput's magnitude — "no data
// yet" is a distinct state from both "just active" and "long idle", and each
// caller needs its own fail-safe default for it (see msSinceRealUserInput).
var hasObservedRealInput = func() bool {
	return lastRealUserInputNano.Load() != 0
}

// msSinceRealUserInput returns milliseconds since the last genuine
// (non-synthetic) mouse/keyboard event. Only meaningful when
// hasObservedRealInput() is true — callers must check that first, since "no
// data yet" needs a different fail-safe default depending on what the caller
// is deciding:
//   - ensureControlNotice's skipLead check wants "no data" to mean "assume
//     present, don't skip the safety lead" (fail safe = keep the warning).
//   - beginSyntheticInput's active-user yield loop wants "no data" to mean
//     "no evidence of current activity, don't block" (fail safe = stay
//     responsive) — the opposite direction.
//
// A single numeric sentinel can't satisfy both: this used to return a huge
// "infinitely long ago" sentinel for "never observed", which fed straight
// into the skipLead check (msSinceRealUserInput() >= userAwayThresholdMS) and
// made it treat "no data yet" as "confirmed nobody's home", skipping the lead
// delay outright. Since aglink-screen.exe is respawned fresh for every
// conversation turn (lastRealUserInputNano always starts at 0, and the hook
// has had no time to observe a real event yet), this meant skipLead was true
// on essentially every session-start call in practice, not just after
// genuine 3-minute idles — collapsing the 1s safety lead to a few
// milliseconds and making the warning toast functionally simultaneous with
// control. Found live: 2026-07-15, "제어하고 나서 알림이 뜬다" (control
// happens, then the notice appears) — instrumented timing showed
// skipLead=true with msSinceReal=1099511627776 (the old sentinel) on a fresh
// process's very first control call, 4ms after the toast finished fading in.
// A first attempt at fixing this by returning 0 instead of the sentinel
// regressed the OTHER caller (the active-user yield loop): "0 < 350ms" reads
// as "user is active right now" forever (since a never-observed
// lastRealUserInputNano never updates), so every control call yielded for the
// full 5s and then errored "user is actively using the mouse/keyboard" — see
// hasObservedRealInput, which lets each caller pick its own default instead.
var msSinceRealUserInput = func() int64 {
	last := lastRealUserInputNano.Load()
	return (time.Now().UnixNano() - last) / int64(time.Millisecond)
}
