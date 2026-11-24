//go:build windows

package worker

import "testing"

// The worker must own a hidden console (CREATE_NO_WINDOW) so the ffmpeg and
// whisper processes it starts inherit it instead of each opening a visible
// console window that a user can close (killing that step with 0xC000013A).
func TestDetachedUsesHiddenConsole(t *testing.T) {
	a := detached()
	const createNoWindow, detachedProcess = 0x08000000, 0x00000008
	if a.CreationFlags&createNoWindow == 0 || a.CreationFlags&detachedProcess != 0 {
		t.Fatalf("creation flags %#x: want CREATE_NO_WINDOW and not DETACHED_PROCESS", a.CreationFlags)
	}
	if a.CreationFlags&0x00000200 == 0 {
		t.Fatal("worker must be in its own process group (Ctrl+C in the launching terminal must not reach it)")
	}
}
