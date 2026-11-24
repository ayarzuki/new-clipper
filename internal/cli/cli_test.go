package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/config"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/testutil"
)

func runMain(t *testing.T, args ...string) (int, map[string]any, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(args, &out, &errb)
	var m map[string]any
	dec := json.NewDecoder(&out)
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("stdout is not JSON: %q (stderr %s)", out.String(), errb.String())
	}
	if dec.More() {
		t.Fatalf("stdout has more than one JSON object: %q", out.String())
	}
	return code, m, errb.String()
}

func errCode(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func noKeys(t *testing.T) {
	for _, k := range []string{"FISH_API_KEY", "GROQ_API_KEY", "DEEPSEEK_API_KEY", "FISH_VOICE_ID"} {
		t.Setenv(k, "")
	}
}

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	lang := fs.String("lang", "", "")
	max := fs.Int("max-clips", 10, "")
	pos, err := ParseInterspersed(fs, []string{"https://x", "--lang", "id", "--max-clips", "5"})
	if err != nil || len(pos) != 1 || pos[0] != "https://x" || *lang != "id" || *max != 5 {
		t.Fatalf("pos=%v lang=%q max=%d err=%v", pos, *lang, *max, err)
	}
	if _, err := ParseInterspersed(fs, []string{"--nope"}); err == nil {
		t.Fatal("unknown flag must fail")
	}
}

func TestRunFakeThenResume(t *testing.T) {
	testutil.RequireFFmpeg(t)
	work := t.TempDir()
	code, m, stderr := runMain(t, "run", "--fake", "demo3", "--template", "bold-pop", "--work-dir", work)
	if code != 0 || m["ok"] != true || m["status"] != "done" {
		t.Fatalf("code=%d out=%v\n%s", code, m, stderr)
	}
	clips := m["clips"].([]any)
	f := clips[0].(map[string]any)["file"].(string)
	if len(clips) != 3 || !filepath.IsAbs(f) {
		t.Fatalf("clips %v", clips)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatalf("clip file missing: %v", err)
	}
	if !strings.Contains(stderr, "--> Stage: ingest") {
		t.Fatalf("stderr: %s", stderr)
	}
	if _, err := os.Stat(filepath.Join(work, ".active")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("slot must be released after run")
	}

	j, _ := job.Open(work, "demo3")
	j.Update(func(m *job.Manifest) { m.Stages["render"], m.Stages["package"] = "pending", "pending" })
	os.Remove(j.Path("clips/01.ass"))
	code, m, stderr = runMain(t, "resume", "demo3", "--work-dir", work)
	if code != 0 || m["status"] != "done" {
		t.Fatalf("resume code=%d %v\n%s", code, m, stderr)
	}
	ass, _ := os.ReadFile(j.Path("clips/01.ass"))
	if !strings.Contains(string(ass), "Style: Default,Liberation Sans,115,") {
		t.Fatalf("resume must replay --template bold-pop:\n%s", string(ass)[:600])
	}
}

func TestRunMissingFileIsBadInput(t *testing.T) {
	work := t.TempDir()
	code, m, _ := runMain(t, "run", "nope.mp4", "--work-dir", work)
	if code != 2 || errCode(m) != "bad_input" {
		t.Fatalf("code=%d %v", code, m)
	}
	if entries, _ := os.ReadDir(work); len(entries) != 0 {
		t.Fatalf("no job dir may be created: %v", entries)
	}
}

func TestRunMissingKeyIsConfig(t *testing.T) {
	noKeys(t)
	f := filepath.Join(t.TempDir(), "talk.mp4")
	os.WriteFile(f, []byte("x"), 0o644)
	code, m, _ := runMain(t, "run", f, "--work-dir", t.TempDir())
	if code != 3 || errCode(m) != "config" || !strings.Contains(m["error"].(map[string]any)["message"].(string), "DEEPSEEK_API_KEY") {
		t.Fatalf("auto ASR falls back to local Whisper, so DeepSeek is the first required key: code=%d %v", code, m)
	}
	code, m, _ = runMain(t, "run", f, "--asr", "fish", "--work-dir", t.TempDir())
	if code != 3 || !strings.Contains(m["error"].(map[string]any)["message"].(string), "FISH_API_KEY") {
		t.Fatalf("--asr fish must require FISH_API_KEY: code=%d %v", code, m)
	}
}

func holdRunning(t *testing.T, work, id string, heartbeat time.Time) {
	t.Helper()
	j, _ := job.Create(work, id, job.Options{Input: id}, heartbeat)
	j.Update(func(m *job.Manifest) { m.Status, m.Heartbeat = "running", heartbeat.UTC().Format(time.RFC3339) })
	if err := job.AcquireSlot(work, id, "hold-"+id, heartbeat); err != nil {
		t.Fatal(err)
	}
}

func TestBusy(t *testing.T) {
	work := t.TempDir()
	holdRunning(t, work, "a", time.Now())
	code, m, _ := runMain(t, "start", "--fake", "b", "--work-dir", work)
	if code != 6 || errCode(m) != "busy" || m["error"].(map[string]any)["job_id"] != "a" {
		t.Fatalf("code=%d %v", code, m)
	}
	if _, err := os.Stat(filepath.Join(work, "b")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("busy start must not create a job dir")
	}
}

func TestStartSpawnsWorker(t *testing.T) {
	work := t.TempDir()
	var gotExe, gotWork, gotID, gotToken, gotFrom string
	orig := Spawn
	Spawn = func(exe, workDir, jobID, token, from string) (int, error) {
		gotExe, gotWork, gotID, gotToken, gotFrom = exe, workDir, jobID, token, from
		return 4242, nil
	}
	t.Cleanup(func() { Spawn = orig })
	code, m, _ := runMain(t, "start", "--fake", "demo4", "--work-dir", work)
	if gotToken == "" || gotFrom != "" {
		t.Fatalf("token %q from %q", gotToken, gotFrom)
	}
	if code != 0 || m["ok"] != true || m["status"] != "queued" || m["job_id"] != "demo4" || gotID != "demo4" || gotExe == "" {
		t.Fatalf("code=%d %v exe=%q id=%q", code, m, gotExe, gotID)
	}
	if !filepath.IsAbs(gotWork) || !strings.HasSuffix(filepath.ToSlash(m["log"].(string)), "demo4/run.log") || m["pid"] != float64(4242) {
		t.Fatalf("%v work=%s", m, gotWork)
	}
	b, _ := os.ReadFile(filepath.Join(work, ".active"))
	if string(b) != "demo4"+"\n"+gotToken {
		t.Fatalf("slot content %q", b)
	}
	if code, m, _ := runMain(t, "start", "--fake", "demo4", "--work-dir", work); code != 6 || errCode(m) != "busy" {
		t.Fatalf("second start of the same job must be busy: %d %v", code, m)
	}
	if code, m, _ := runMain(t, "resume", "demo4", "--work-dir", work); code != 6 || errCode(m) != "busy" {
		t.Fatalf("resume of a queued/running job must be busy: %d %v", code, m)
	}
}

func TestWaitTimeoutStillRunning(t *testing.T) {
	work := t.TempDir()
	holdRunning(t, work, "a", time.Now())
	pollInterval = 50 * time.Millisecond
	code, m, _ := runMain(t, "wait", "a", "--timeout", "300ms", "--work-dir", work)
	if code != 7 || errCode(m) != "still_running" || m["status"] != "running" {
		t.Fatalf("code=%d %v", code, m)
	}
}

func TestWaitFailedJob(t *testing.T) {
	work := t.TempDir()
	j, _ := job.Create(work, "f", job.Options{}, time.Now())
	e := apperr.HTTP("fish", 401, []byte("bad key"))
	e.Stage = "asr"
	j.Update(func(m *job.Manifest) { m.Status, m.Error, m.ErrorInfo = "failed", e.Message, e })
	code, m, _ := runMain(t, "wait", "f", "--work-dir", work)
	if code != 4 || m["ok"] != false || errCode(m) != "provider_error" {
		t.Fatalf("code=%d %v", code, m)
	}
}

func TestStatusReapsStale(t *testing.T) {
	work := t.TempDir()
	holdRunning(t, work, "s", time.Now().Add(-5*time.Minute))
	code, m, _ := runMain(t, "status", "s", "--work-dir", work)
	if code != 0 || m["status"] != "failed" || !strings.HasPrefix(m["error"].(string), "worker died") {
		t.Fatalf("code=%d %v", code, m)
	}
	code, m, _ = runMain(t, "status", "missing", "--work-dir", work)
	if code != 2 || errCode(m) != "bad_input" {
		t.Fatalf("missing job: code=%d %v", code, m)
	}
}

func TestCleanKeepsUserFile(t *testing.T) {
	work := t.TempDir()
	user := filepath.Join(t.TempDir(), "mine.mp4")
	os.WriteFile(user, []byte("user video"), 0o644)
	a, _ := job.Create(work, "local", job.Options{Input: user}, time.Now())
	a.Update(func(m *job.Manifest) { m.Status, m.SourcePath = "done", user })
	os.WriteFile(a.Path("audio.ogg"), bytes.Repeat([]byte("a"), 100), 0o644)
	b, _ := job.Create(work, "url", job.Options{Input: "https://y/x"}, time.Now())
	src, _ := filepath.Abs(b.Path("source.mp4"))
	b.Update(func(m *job.Manifest) { m.Status, m.SourcePath = "done", src })
	os.WriteFile(src, bytes.Repeat([]byte("v"), 1000), 0o644)
	os.MkdirAll(b.Path("asr_chunks"), 0o755)
	os.WriteFile(b.Path("asr_chunks/chunk_00.ogg"), []byte("c"), 0o644)
	code, m, _ := runMain(t, "clean", "--done", "--work-dir", work)
	if code != 0 || len(m["cleaned"].([]any)) != 2 {
		t.Fatalf("code=%d %v", code, m)
	}
	if _, err := os.Stat(user); err != nil {
		t.Fatal("user's own file must never be deleted")
	}
	for _, p := range []string{a.Path("audio.ogg"), src, b.Path("asr_chunks")} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s not cleaned", p)
		}
	}
	freed := 0.0
	for _, c := range m["cleaned"].([]any) {
		freed += c.(map[string]any)["freed_bytes"].(float64)
	}
	if freed != 1101 {
		t.Fatalf("freed %v", freed)
	}
}

func TestTemplatesAndVersion(t *testing.T) {
	code, m, _ := runMain(t, "templates")
	ts := m["templates"].([]any)
	if code != 0 || len(ts) != 8 || ts[0].(map[string]any)["id"] != "bold-pop" || ts[0].(map[string]any)["effect"] != "pop" {
		t.Fatalf("%v", m)
	}
	code, m, _ = runMain(t, "version")
	if code != 0 || m["ok"] != true || m["version"] != "dev" {
		t.Fatalf("%v", m)
	}
	code, m, _ = runMain(t, "frobnicate")
	if code != 2 || errCode(m) != "bad_input" {
		t.Fatalf("unknown command: %d %v", code, m)
	}
}

func TestList(t *testing.T) {
	work := t.TempDir()
	job.Create(work, "b", job.Options{Input: "two"}, time.Now())
	job.Create(work, "a", job.Options{Input: "one"}, time.Now())
	code, m, _ := runMain(t, "list", "--work-dir", work)
	jobs := m["jobs"].([]any)
	if code != 0 || len(jobs) != 2 || jobs[0].(map[string]any)["job_id"] != "a" || jobs[1].(map[string]any)["source"] != "two" {
		t.Fatalf("%v", m)
	}
	for _, k := range []string{"job_id", "status", "source", "created", "clip_count"} {
		if _, ok := jobs[0].(map[string]any)[k]; !ok {
			t.Fatalf("missing %s", k)
		}
	}
}

func TestDefaultAddr(t *testing.T) {
	t.Setenv("PORT", "")
	if got := serveAddr(config.FromEnv()); got != "127.0.0.1:8765" {
		t.Fatalf("got %s", got)
	}
	t.Setenv("PORT", "9000")
	if got := serveAddr(config.FromEnv()); got != "127.0.0.1:9000" {
		t.Fatalf("got %s", got)
	}
}

func TestResumeMissingKeyMarksJobFailed(t *testing.T) {
	noKeys(t)
	work := t.TempDir()
	job.Create(work, "k", job.Options{Input: "x.mp4", ASR: "fish"}, time.Now())
	code, m, _ := runMain(t, "resume", "k", "--work-dir", work)
	if code != 3 || errCode(m) != "config" {
		t.Fatalf("code=%d %v", code, m)
	}
	j, _ := job.Open(work, "k")
	if j.M.Status != "failed" || !strings.Contains(j.M.Error, "FISH_API_KEY") || j.M.ErrorInfo == nil {
		t.Fatalf("job must be marked failed with the key error: %+v", j.M)
	}
}

func stubSpawn(t *testing.T) *[]string {
	t.Helper()
	got := &[]string{}
	orig := Spawn
	Spawn = func(exe, workDir, jobID, token, from string) (int, error) {
		*got = []string{jobID, token, from}
		return 7, nil
	}
	t.Cleanup(func() { Spawn = orig })
	return got
}

func TestResumeDetachRelaunchesFailedJob(t *testing.T) {
	work := t.TempDir()
	got := stubSpawn(t)
	j, _ := job.Create(work, "f", job.Options{Input: "f", Fake: true}, time.Now().Add(-time.Hour))
	j.Update(func(m *job.Manifest) { m.Status, m.Error, m.ReapedPID = "failed", "boom", 99 })
	code, m, _ := runMain(t, "resume", "f", "--detach", "--from-stage", "render", "--work-dir", work)
	if code != 0 || m["status"] != "queued" || m["job_id"] != "f" {
		t.Fatalf("code=%d %v", code, m)
	}
	if (*got)[0] != "f" || (*got)[1] == "" || (*got)[2] != "render" {
		t.Fatalf("spawn got %v", *got)
	}
	j2, _ := job.Open(work, "f")
	if j2.M.Status != "queued" || j2.M.Error != "" || j2.M.ErrorInfo != nil || j2.M.Heartbeat == "" || j2.M.ReapedPID != 0 {
		t.Fatalf("relaunched job must be reset to queued: %+v", j2.M)
	}
	if job.IsStale(j2.M, time.Now()) {
		t.Fatal("a just-relaunched job must not look stale")
	}
}

func TestStartExistingJobPassesFromStage(t *testing.T) {
	work := t.TempDir()
	got := stubSpawn(t)
	j, _ := job.Create(work, "g", job.Options{Input: "g", Fake: true}, time.Now())
	j.Update(func(m *job.Manifest) { m.Status, m.Error = "failed", "boom" })
	code, m, _ := runMain(t, "start", "--fake", "g", "--from-stage", "select", "--work-dir", work)
	if code != 0 || (*got)[2] != "select" {
		t.Fatalf("code=%d %v spawn %v", code, m, *got)
	}
	if j2, _ := job.Open(work, "g"); j2.M.Status != "queued" || j2.M.Error != "" {
		t.Fatalf("%+v", j2.M)
	}
}

func TestResumeUsesWorkerToken(t *testing.T) {
	work := t.TempDir()
	j, _ := job.Create(work, "w", job.Options{Input: "w", Fake: true}, time.Now())
	j.Update(func(m *job.Manifest) {
		for _, s := range job.Stages {
			m.Stages[s] = "done"
		}
	})
	if err := job.AcquireSlot(work, "w", "worker-tok", time.Now()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIPPER_SLOT_TOKEN", "worker-tok")
	if code, m, _ := runMain(t, "resume", "w", "--work-dir", work); code != 0 || m["status"] != "done" {
		t.Fatalf("worker with the slot token must run: %d %v", code, m)
	}
	if _, err := os.Stat(filepath.Join(work, ".active")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("slot must be released")
	}
}

func TestRunDefaultASRIsAuto(t *testing.T) {
	fs := newFlags("run")
	f := addRunFlags(fs, config.FromEnv())
	if f.asr != "auto" {
		t.Fatalf("default --asr = %q, want auto", f.asr)
	}
}

func TestLayoutFlags(t *testing.T) {
	work := t.TempDir()
	got := stubSpawn(t)
	code, m, _ := runMain(t, "start", "--fake", "lay", "--layout", "split", "--facecam", "0.7,0.6,0.3,0.4", "--work-dir", work)
	if code != 0 || (*got)[0] != "lay" {
		t.Fatalf("code=%d %v", code, m)
	}
	j, _ := job.Open(work, "lay")
	if j.M.Options.Layout != "split" || j.M.Options.Facecam != "0.7,0.6,0.3,0.4" {
		t.Fatalf("%+v", j.M.Options)
	}
	for _, bad := range [][]string{{"--layout", "diagonal"}, {"--facecam", "1,2,3"}, {"--captions", "everyone"}} {
		args := append([]string{"start", "--fake", "bad", "--work-dir", t.TempDir()}, bad...)
		if code, m, _ := runMain(t, args...); code != 2 || errCode(m) != "bad_input" {
			t.Fatalf("%v: code=%d %v", bad, code, m)
		}
	}
	fs := newFlags("run")
	if f := addRunFlags(fs, config.FromEnv()); f.layout != "auto" {
		t.Fatalf("default layout %q", f.layout)
	}
}

func TestMaxClipsRangeAndResumeOverride(t *testing.T) {
	for _, n := range []string{"0", "51"} {
		if code, m, _ := runMain(t, "start", "--fake", "n"+n, "--max-clips", n, "--work-dir", t.TempDir()); code != 2 || errCode(m) != "bad_input" {
			t.Fatalf("--max-clips %s: code=%d %v", n, code, m)
		}
	}
	work := t.TempDir()
	got := stubSpawn(t)
	j, _ := job.Create(work, "mc", job.Options{Input: "mc", Fake: true, MaxClips: 10}, time.Now())
	j.Update(func(m *job.Manifest) { m.Status = "done" })
	code, m, _ := runMain(t, "resume", "mc", "--from-stage", "select", "--max-clips", "20", "--detach", "--work-dir", work)
	if code != 0 || (*got)[2] != "select" {
		t.Fatalf("code=%d %v spawn %v", code, m, *got)
	}
	if j2, _ := job.Open(work, "mc"); j2.M.Options.MaxClips != 20 {
		t.Fatalf("resume --max-clips must update the job: %d", j2.M.Options.MaxClips)
	}
	if code, m, _ := runMain(t, "resume", "mc", "--max-clips", "99", "--work-dir", work); code != 2 || errCode(m) != "bad_input" {
		t.Fatalf("resume range check: code=%d %v", code, m)
	}
}

func TestCaptionsFlag(t *testing.T) {
	fs := newFlags("run")
	if f := addRunFlags(fs, config.FromEnv()); f.captions != "auto" {
		t.Fatalf("default captions %q", f.captions)
	}
	work := t.TempDir()
	got := stubSpawn(t)
	if code, m, _ := runMain(t, "start", "--fake", "cap", "--captions", "streamer", "--work-dir", work); code != 0 {
		t.Fatalf("code=%d %v", code, m)
	}
	if j, _ := job.Open(work, "cap"); j.M.Options.Captions != "streamer" {
		t.Fatalf("%+v", j.M.Options)
	}
	work = t.TempDir()
	j, _ := job.Create(work, "cap", job.Options{Input: "cap", Fake: true, MaxClips: 10}, time.Now())
	j.Update(func(m *job.Manifest) { m.Status = "done" })
	if code, m, _ := runMain(t, "resume", "cap", "--from-stage", "render", "--captions", "all", "--detach", "--work-dir", work); code != 0 || (*got)[2] != "render" {
		t.Fatalf("code=%d %v spawn %v", code, m, *got)
	}
	if j2, _ := job.Open(work, "cap"); j2.M.Options.Captions != "all" {
		t.Fatalf("resume --captions must update the job: %q", j2.M.Options.Captions)
	}
	if code, m, _ := runMain(t, "resume", "cap", "--captions", "nobody", "--work-dir", work); code != 2 || errCode(m) != "bad_input" {
		t.Fatalf("resume captions check: code=%d %v", code, m)
	}
}
