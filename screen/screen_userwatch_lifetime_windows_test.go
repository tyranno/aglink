//go:build windows

package main

import (
	"testing"
	"time"
)

// The low-level hooks stall every program's input whenever this process is
// slow to answer them, so they must only be installed while control is in
// progress — not for the life of the process. These tests install the real
// hooks for a few hundred milliseconds.

func withShortWatchIdle(t *testing.T, d time.Duration) {
	t.Helper()
	orig := userWatchIdleTimeout
	userWatchIdleTimeout = d
	t.Cleanup(func() {
		watchMu.Lock()
		stopWatcherLocked()
		watchMu.Unlock()
		userWatchIdleTimeout = orig
	})
}

func watcherInstalled() bool {
	watchMu.Lock()
	defer watchMu.Unlock()
	return watchThreadID != 0
}

func waitWatcher(want bool, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if watcherInstalled() == want && userWatcherOK.Load() == want {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestUserInputWatcherRemovedAfterIdle(t *testing.T) {
	withShortWatchIdle(t, 200*time.Millisecond)

	installUserInputWatcher()
	if !watcherInstalled() || !userWatcherOK.Load() {
		t.Fatal("hooks not installed by installUserInputWatcher")
	}
	if !waitWatcher(false, 2*time.Second) {
		t.Fatal("hooks still installed after the idle timeout")
	}

	// A later control op installs them again.
	installUserInputWatcher()
	if !watcherInstalled() || !userWatcherOK.Load() {
		t.Fatal("hooks not re-installed after an idle removal")
	}
}

func TestUserInputWatcherRenewedByUse(t *testing.T) {
	withShortWatchIdle(t, 300*time.Millisecond)

	installUserInputWatcher()
	for i := 0; i < 5; i++ { // 500ms of steady use: longer than the timeout
		time.Sleep(100 * time.Millisecond)
		installUserInputWatcher()
	}
	if !watcherInstalled() {
		t.Fatal("hooks removed while control ops kept renewing them")
	}
	if !waitWatcher(false, 2*time.Second) {
		t.Fatal("hooks not removed once use stopped")
	}
}

func TestUserInputWatcherPinnedDuringRecording(t *testing.T) {
	withShortWatchIdle(t, 150*time.Millisecond)

	release := pinUserInputWatcher()
	time.Sleep(500 * time.Millisecond)
	if !watcherInstalled() || !userWatcherOK.Load() {
		release()
		t.Fatal("pinned hooks removed by the idle timeout")
	}
	release()
	release() // idempotent
	if !waitWatcher(false, 2*time.Second) {
		t.Fatal("hooks not removed after the pin was released")
	}
}

func TestSeedRealInputIgnoresOwnInput(t *testing.T) {
	origReal, origSyn := lastRealUserInputNano.Load(), lastSyntheticInput.Load()
	t.Cleanup(func() {
		lastRealUserInputNano.Store(origReal)
		lastSyntheticInput.Store(origSyn)
	})

	// Our own synthetic input is the latest thing that happened: not the user's.
	lastRealUserInputNano.Store(0)
	lastSyntheticInput.Store(time.Now().Add(time.Hour).UnixNano())
	seedRealInputFromLastInputInfo()
	if lastRealUserInputNano.Load() != 0 {
		t.Fatal("seeded real input from what was our own synthetic input")
	}

	// No synthetic input ever: the system's last input is the user's.
	lastSyntheticInput.Store(0)
	seedRealInputFromLastInputInfo()
	got := lastRealUserInputNano.Load()
	if got == 0 || got > time.Now().UnixNano() {
		t.Fatalf("expected a past real-input time from GetLastInputInfo, got %d", got)
	}

	// Never moves the timestamp backwards.
	future := time.Now().Add(time.Minute).UnixNano()
	lastRealUserInputNano.Store(future)
	seedRealInputFromLastInputInfo()
	if lastRealUserInputNano.Load() != future {
		t.Fatal("seed moved lastRealUserInputNano backwards")
	}
}
