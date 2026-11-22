// Package testutil holds helpers shared by tests that need real binaries.
package testutil

import (
	"os/exec"
	"testing"
)

// RequireFFmpeg skips the test under -short or when ffmpeg/ffprobe are missing.
func RequireFFmpeg(t testing.TB) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs ffmpeg; skipped with -short")
	}
	for _, b := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("%s not on PATH", b)
		}
	}
}
