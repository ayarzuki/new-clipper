package job

import (
	"crypto/rand"
	"encoding/hex"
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

// NewToken returns the secret a launcher hands to the worker it spawns, so
// only that worker can re-enter the slot the launcher took.
func NewToken() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func readSlot(path string) (holder, token string, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	holder, token, _ = strings.Cut(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(holder), strings.TrimSpace(token), nil
}

// AcquireSlot makes jobID the single active job. Re-entry is allowed only
// with the token the slot was taken with; any other caller, including one
// for the same job id, gets busy while that job is alive. The slot file is
// published with a hard link so it appears atomically with its content.
func AcquireSlot(workDir, jobID, token string, now time.Time) error {
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}
	path := slotPath(workDir)
	tmp := filepath.Join(workDir, ".active."+NewToken()+".tmp")
	if err := os.WriteFile(tmp, []byte(jobID+"\n"+token), 0o644); err != nil {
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
		holder, holderToken, rerr := readSlot(path)
		if rerr != nil {
			continue
		}
		if holder == jobID && token != "" && holderToken == token {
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
		if cur, _, _ := readSlot(path); cur == holder {
			os.Remove(path)
		}
	}
	holder, _, _ := readSlot(path)
	return busy(holder)
}

// ReleaseSlot frees the slot only for the holder that took it with token.
func ReleaseSlot(workDir, jobID, token string) {
	if holder, t, err := readSlot(slotPath(workDir)); err == nil && holder == jobID && t == token {
		os.Remove(slotPath(workDir))
	}
}

// Relaunch resets a reopened job so it reads as freshly queued: no stale
// error, a fresh heartbeat, and no reaped marker.
func Relaunch(j *Job, now time.Time) error {
	return j.Update(func(m *Manifest) {
		m.Status, m.Error, m.ErrorInfo, m.Progress, m.ReapedPID = "queued", "", nil, nil, 0
		m.Heartbeat = now.UTC().Format(time.RFC3339)
	})
}
