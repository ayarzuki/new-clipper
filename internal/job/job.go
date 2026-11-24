package job

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

type Job struct {
	Dir string
	M   Manifest
	mu  sync.Mutex
	// owner is this process's pid once it runs the job (StartHeartbeat);
	// writes are then refused if another process reaped that pid.
	owner    int
	onReaped func()
	reaped   bool
}

const (
	staleAfter = 60 * time.Second
	// deadAfter reaps even when the pid exists, which covers pid reuse.
	deadAfter = 10 * time.Minute
)

func Create(workDir, id string, opts Options, now time.Time) (*Job, error) {
	j := &Job{Dir: filepath.Join(workDir, id)}
	if err := os.MkdirAll(filepath.Join(j.Dir, "clips"), 0o755); err != nil {
		return nil, apperr.New(apperr.Internal, "create job dir: %v", err)
	}
	j.M = Manifest{
		JobID: id, Source: opts.Input, Status: "queued", Created: now.UTC().Format(time.RFC3339),
		TargetLenS: opts.TargetLen, Stages: map[string]string{}, Options: opts,
	}
	for _, s := range Stages {
		j.M.Stages[s] = "pending"
	}
	return j, j.write()
}

// readManifest retries briefly: on Windows a reader can be refused (or see
// the file missing) for a moment while a writer renames the new manifest
// over the old one.
func readManifest(path string) ([]byte, error) {
	var b []byte
	var err error
	for i := 0; i < 20; i++ {
		if b, err = os.ReadFile(path); err == nil {
			return b, nil
		}
		if _, serr := os.Stat(filepath.Dir(path)); serr != nil {
			return nil, err
		}
		time.Sleep(15 * time.Millisecond)
	}
	return nil, err
}

func Open(workDir, id string) (*Job, error) {
	j := &Job{Dir: filepath.Join(workDir, id)}
	b, err := readManifest(j.Path("manifest.json"))
	if err != nil {
		return nil, apperr.New(apperr.BadInput, "job not found: %s", id)
	}
	if err := json.Unmarshal(b, &j.M); err != nil {
		return nil, apperr.New(apperr.Internal, "corrupt manifest for %s: %v", id, err)
	}
	if j.M.JobID == "" {
		j.M.JobID = id
	}
	if j.M.Stages == nil {
		j.M.Stages = map[string]string{}
	}
	return j, nil
}

func (j *Job) Path(rel string) string { return filepath.Join(j.Dir, filepath.FromSlash(rel)) }

func (j *Job) Update(fn func(*Manifest)) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	fn(&j.M)
	return j.write()
}

// Snapshot returns a copy of the manifest safe to read while a heartbeat runs.
func (j *Job) Snapshot() Manifest {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.M
}

func (j *Job) write() error {
	if j.owner != 0 {
		var disk Manifest
		if b, err := os.ReadFile(j.Path("manifest.json")); err == nil && json.Unmarshal(b, &disk) == nil &&
			disk.ReapedPID == j.owner {
			if !j.reaped && j.onReaped != nil {
				go j.onReaped()
			}
			j.reaped = true
			return apperr.New(apperr.Internal, "job %s was marked dead by another process; stopping", j.M.JobID)
		}
	}
	b, err := json.MarshalIndent(j.M, "", "  ")
	if err != nil {
		return err
	}
	tmp := j.Path("manifest.json.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return apperr.New(apperr.Internal, "write manifest: %v", err)
	}
	// Windows refuses the rename while a reader holds the file open; retry briefly.
	for i := 0; ; i++ {
		err = os.Rename(tmp, j.Path("manifest.json"))
		if err == nil || i == 20 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		return apperr.New(apperr.Internal, "write manifest: %v", err)
	}
	return nil
}

func List(workDir string) ([]Manifest, error) {
	entries, err := os.ReadDir(workDir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Manifest{}, nil
	}
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].Name() < entries[b].Name() })
	out := []Manifest{}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		if j, err := Open(workDir, name); err == nil {
			out = append(out, j.M)
		} else if _, err := os.Stat(filepath.Join(workDir, name, "metadata.json")); err == nil {
			out = append(out, Manifest{JobID: name, Status: "done"})
		}
	}
	return out, nil
}

func parseTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// IsStale reports a queued/running job whose worker stopped refreshing its heartbeat.
func silence(m Manifest, now time.Time) (time.Duration, bool) {
	ref := m.Heartbeat
	if ref == "" {
		ref = m.Created
	}
	t, ok := parseTime(ref)
	if !ok {
		return 0, false
	}
	return now.Sub(t), true
}

func IsStale(m Manifest, now time.Time) bool {
	d, ok := silence(m, now)
	return m.Active() && ok && d > staleAfter
}

// ReapIfStale marks a job failed when its worker stopped heartbeating. A
// worker whose process still exists is given up to deadAfter (a paused VM).
func ReapIfStale(j *Job, now time.Time) (bool, error) {
	m := j.Snapshot()
	if !IsStale(m, now) {
		return false, nil
	}
	if d, _ := silence(m, now); pidAlive(m.PID) && d < deadAfter {
		return false, nil
	}
	err := j.Update(func(m *Manifest) {
		hb := m.Heartbeat
		if hb == "" {
			hb = "never"
		}
		msg := fmt.Sprintf("worker died (pid %d, last heartbeat %s)", m.PID, hb)
		stage := ""
		for _, s := range Stages {
			if m.Stages[s] == "running" {
				m.Stages[s] = "failed"
				stage = s
			}
		}
		m.Status, m.Error, m.ReapedPID = "failed", msg, m.PID
		m.ErrorInfo = &apperr.Error{Code: apperr.Internal, Stage: stage, Message: msg, Retryable: true,
			Hint: "resume the job with: new-clipper resume " + m.JobID}
	})
	return err == nil, err
}

// StartHeartbeat marks this process as the job's worker and refreshes the
// heartbeat. onReaped is called once if another process declares it dead.
func (j *Job) StartHeartbeat(ctx context.Context, interval time.Duration, onReaped func()) {
	j.mu.Lock()
	j.owner, j.onReaped = os.Getpid(), onReaped
	j.mu.Unlock()
	beat := func() {
		j.Update(func(m *Manifest) {
			m.PID = os.Getpid()
			m.Heartbeat = time.Now().UTC().Format(time.RFC3339)
		})
	}
	beat()
	go func() {
		tk := time.NewTicker(interval)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				beat()
			}
		}
	}()
}
