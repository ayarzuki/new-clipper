package fonts

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExtractFonts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".fonts")
	if err := Extract(dir); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 7 {
		t.Fatalf("want 7 files, got %d", len(entries))
	}
	p := filepath.Join(dir, "LiberationSans-Regular.ttf")
	st1, _ := os.Stat(p)
	b, _ := os.ReadFile(p)
	if len(b) < 4 || b[0] != 0 || b[1] != 1 || b[2] != 0 || b[3] != 0 {
		t.Fatal("not a TrueType file")
	}
	time.Sleep(20 * time.Millisecond)
	if err := Extract(dir); err != nil {
		t.Fatal(err)
	}
	st2, _ := os.Stat(p)
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Fatal("second Extract must not rewrite existing files")
	}
}
