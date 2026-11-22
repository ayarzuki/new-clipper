package job

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

func slotPath(workDir string) string { return filepath.Join(workDir, ".active") }

func busy(holder string) error {
	e := apperr.New(apperr.Busy, "a job is already running: %s", holder)
	e.JobID, e.Retryable = holder, true
	e.Hint = "wait for it: new-clipper wait " + holder
	return e
}

// AcquireSlot makes jobID the single active job. The slot file is published
// with a hard link so it appears atomically with its content.
func AcquireSlot(workDir, jobID string, now time.Time) error {
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}
	path := slotPath(workDir)
	tmp := filepath.Join(workDir, ".active."+jobID+".tmp")
	if err := os.WriteFile(tmp, []byte(jobID), 0o644); err != nil {
		return err
	}
	defer os.Remove(tmp)
	for attempt := 0; attempt < 3; attempt++ {
		err := os.Link(tmp, path)
		if err == nil {
			return nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			continue
		}
		holder := strings.TrimSpace(string(b))
		if holder == jobID {
			return nil
		}
		if hj, oerr := Open(workDir, holder); oerr == nil {
			reaped, _ := ReapIfStale(hj, now)
			if !reaped && hj.Snapshot().Active() {
				return busy(holder)
			}
		} else if st, serr := os.Stat(path); serr == nil && now.Sub(st.ModTime()) < staleAfter {
			// The holder may be between taking the slot and writing its manifest.
			return busy(holder)
		}
		if cur, _ := os.ReadFile(path); strings.TrimSpace(string(cur)) == holder {
			os.Remove(path)
		}
	}
	b, _ := os.ReadFile(path)
	return busy(strings.TrimSpace(string(b)))
}

func ReleaseSlot(workDir, jobID string) {
	if b, err := os.ReadFile(slotPath(workDir)); err == nil && strings.TrimSpace(string(b)) == jobID {
		os.Remove(slotPath(workDir))
	}
}
