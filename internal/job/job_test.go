package job

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

var t0 = time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)

func TestCreateOpenRoundTrip(t *testing.T) {
	dir := t.TempDir()
	opts := Options{Input: "talk.mp4", ASR: "fish", Template: "bold-pop", TargetLen: 45, MaxClips: 10}
	if _, err := Create(dir, "j1", opts, t0); err != nil {
		t.Fatal(err)
	}
	j, err := Open(dir, "j1")
	if err != nil {
		t.Fatal(err)
	}
	if j.M.Status != "queued" || j.M.Source != "talk.mp4" || j.M.TargetLenS != 45 || j.M.Options != opts {
		t.Fatalf("manifest: %+v", j.M)
	}
	for _, s := range Stages {
		if j.M.Stages[s] != "pending" {
			t.Fatalf("stage %s = %q", s, j.M.Stages[s])
		}
	}
	if j.Path("clips/01.ass") != filepath.Join(dir, "j1", "clips", "01.ass") {
		t.Fatalf("path: %s", j.Path("clips/01.ass"))
	}
}

func TestOpenMissingIsBadInput(t *testing.T) {
	_, err := Open(t.TempDir(), "nope")
	if e := apperr.As(err); e == nil || e.Code != apperr.BadInput {
		t.Fatalf("got %v", err)
	}
}

func copyDemo(t *testing.T, dst string) {
	t.Helper()
	os.MkdirAll(filepath.Join(dst, "demo-job"), 0o755)
	b, err := os.ReadFile("testdata/demo-job/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dst, "demo-job", "manifest.json"), b, 0o644)
}

func TestOpenDemoJobManifest(t *testing.T) {
	dir := t.TempDir()
	copyDemo(t, dir)
	j, err := Open(dir, "demo-job")
	if err != nil {
		t.Fatal(err)
	}
	if j.M.Status != "done" || j.M.ClipCount != 3 || j.M.DurationS != 150 {
		t.Fatalf("%+v", j.M)
	}
}

func TestUpdateIsAtomic(t *testing.T) {
	dir := t.TempDir()
	j, _ := Create(dir, "j1", Options{}, t0)
	if err := j.Update(func(m *Manifest) { m.Status = "running"; m.Stages["ingest"] = "running" }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(j.Path("manifest.json.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("tmp file left behind")
	}
	var m Manifest
	b, _ := os.ReadFile(j.Path("manifest.json"))
	if err := json.Unmarshal(b, &m); err != nil || m.Status != "running" {
		t.Fatalf("persisted: %v %+v", err, m)
	}
}

func TestIsStale(t *testing.T) {
	now := t0.Add(10 * time.Minute)
	hb := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	cases := []struct {
		m    Manifest
		want bool
	}{
		{Manifest{Status: "running", Heartbeat: hb(61 * time.Second)}, true},
		{Manifest{Status: "running", Heartbeat: hb(30 * time.Second)}, false},
		{Manifest{Status: "queued", Created: hb(61 * time.Second)}, true},
		{Manifest{Status: "queued", Created: hb(10 * time.Second)}, false},
		{Manifest{Status: "queued", Created: hb(5 * time.Minute), Heartbeat: hb(5 * time.Second)}, false},
		{Manifest{Status: "done", Heartbeat: hb(time.Hour)}, false},
		{Manifest{Status: "failed"}, false},
	}
	for i, c := range cases {
		if got := IsStale(c.m, now); got != c.want {
			t.Errorf("case %d: IsStale = %v, want %v", i, got, c.want)
		}
	}
}

func TestReapIfStale(t *testing.T) {
	dir := t.TempDir()
	j, _ := Create(dir, "j1", Options{}, t0)
	j.Update(func(m *Manifest) {
		m.Status, m.PID, m.Heartbeat = "running", 4242, t0.Format(time.RFC3339)
		m.Stages["ingest"], m.Stages["asr"] = "done", "running"
	})
	reaped, err := ReapIfStale(j, t0.Add(2*time.Minute))
	if err != nil || !reaped {
		t.Fatalf("reaped=%v err=%v", reaped, err)
	}
	j2, _ := Open(dir, "j1")
	if j2.M.Status != "failed" || j2.M.Stages["asr"] != "failed" || j2.M.Stages["ingest"] != "done" {
		t.Fatalf("%+v", j2.M)
	}
	if !strings.HasPrefix(j2.M.Error, "worker died (pid 4242") || j2.M.ErrorInfo == nil || j2.M.ErrorInfo.Stage != "asr" {
		t.Fatalf("error: %q %+v", j2.M.Error, j2.M.ErrorInfo)
	}
	if again, _ := ReapIfStale(j2, t0.Add(3*time.Minute)); again {
		t.Fatal("failed job must not be reaped twice")
	}
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	Create(dir, "b-job", Options{}, t0)
	Create(dir, "a-job", Options{}, t0)
	os.MkdirAll(filepath.Join(dir, "empty"), 0o755)
	os.MkdirAll(filepath.Join(dir, ".fonts"), 0o755)
	ms, err := List(dir)
	if err != nil || len(ms) != 2 || ms[0].JobID != "a-job" || ms[1].JobID != "b-job" {
		t.Fatalf("%v %+v", err, ms)
	}
	if ms, err := List(filepath.Join(dir, "missing")); err != nil || len(ms) != 0 {
		t.Fatalf("missing work dir: %v %v", err, ms)
	}
}

func TestAcquireSlotConcurrent(t *testing.T) {
	dir := t.TempDir()
	ids := []string{"j0", "j1", "j2", "j3", "j4", "j5", "j6", "j7", "j8", "j9"}
	for _, id := range ids {
		Create(dir, id, Options{}, t0)
	}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = AcquireSlot(dir, id, "tok-"+id, t0.Add(5*time.Second)) }()
	}
	wg.Wait()
	winner, wins := "", 0
	for i, err := range errs {
		if err == nil {
			wins++
			winner = ids[i]
		}
	}
	if wins != 1 {
		t.Fatalf("want exactly 1 winner, got %d: %v", wins, errs)
	}
	for _, err := range errs {
		if err == nil {
			continue
		}
		e := apperr.As(err)
		if e.Code != apperr.Busy || e.JobID != winner || !e.Retryable {
			t.Fatalf("loser error: %+v (winner %s)", e, winner)
		}
	}
}

func TestAcquireSlotSelfAndStale(t *testing.T) {
	dir := t.TempDir()
	now := t0.Add(5 * time.Second)
	a, _ := Create(dir, "a", Options{}, t0)
	Create(dir, "b", Options{}, t0)
	if err := AcquireSlot(dir, "a", "ta", now); err != nil {
		t.Fatal(err)
	}
	if err := AcquireSlot(dir, "a", "ta", now); err != nil {
		t.Fatalf("holder with its token must re-acquire: %v", err)
	}
	if err := AcquireSlot(dir, "b", "tb", now); apperr.As(err).Code != apperr.Busy {
		t.Fatalf("want busy, got %v", err)
	}
	a.Update(func(m *Manifest) { m.Status = "done" })
	if err := AcquireSlot(dir, "b", "tb", now); err != nil {
		t.Fatalf("done holder must release: %v", err)
	}
	Create(dir, "c", Options{}, t0)
	if err := AcquireSlot(dir, "c", "tc", t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("stale holder must be reaped: %v", err)
	}
	b, _ := Open(dir, "b")
	if b.M.Status != "failed" {
		t.Fatalf("stale holder not reaped: %s", b.M.Status)
	}
	ReleaseSlot(dir, "b", "tb")
	if _, err := os.Stat(filepath.Join(dir, ".active")); err != nil {
		t.Fatal("release by a non-holder must not remove the slot")
	}
	ReleaseSlot(dir, "c", "tc")
	if _, err := os.Stat(filepath.Join(dir, ".active")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("holder release must remove the slot")
	}
}

func TestHeartbeat(t *testing.T) {
	dir := t.TempDir()
	j, _ := Create(dir, "j1", Options{}, t0)
	ctx, cancel := context.WithCancel(context.Background())
	j.StartHeartbeat(ctx, 10*time.Millisecond, nil)
	time.Sleep(50 * time.Millisecond)
	cancel()
	time.Sleep(30 * time.Millisecond) // let the heartbeat goroutine finish its last write before TempDir cleanup
	j2, err := Open(dir, "j1")
	if err != nil || j2.M.PID != os.Getpid() || j2.M.Heartbeat == "" {
		t.Fatalf("%+v", j2.M)
	}
}

func TestAcquireSlotFreshHolderWithoutManifestIsBusy(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".active"), []byte("starting"), 0o644)
	Create(dir, "late", Options{}, t0)
	if err := AcquireSlot(dir, "late", "tl", time.Now()); apperr.As(err).Code != apperr.Busy {
		t.Fatalf("a just-created slot must be respected, got %v", err)
	}
	old := time.Now().Add(-2 * time.Minute)
	os.Chtimes(filepath.Join(dir, ".active"), old, old)
	if err := AcquireSlot(dir, "late", "tl", time.Now()); err != nil {
		t.Fatalf("an old slot with no holder manifest must be taken over: %v", err)
	}
}

func TestAcquireSlotTokenReentry(t *testing.T) {
	dir := t.TempDir()
	now := t0.Add(5 * time.Second)
	Create(dir, "x", Options{}, t0)
	if err := AcquireSlot(dir, "x", "t1", now); err != nil {
		t.Fatal(err)
	}
	if err := AcquireSlot(dir, "x", "t1", now); err != nil {
		t.Fatalf("same token must re-enter: %v", err)
	}
	for _, tok := range []string{"t2", ""} {
		if e := apperr.As(AcquireSlot(dir, "x", tok, now)); e == nil || e.Code != apperr.Busy || e.JobID != "x" {
			t.Fatalf("token %q on an active same-id job must be busy, got %v", tok, e)
		}
	}
}

func TestReapRespectsLiveProcess(t *testing.T) {
	dir := t.TempDir()
	j, _ := Create(dir, "live", Options{}, t0)
	j.Update(func(m *Manifest) { m.Status, m.PID, m.Heartbeat = "running", os.Getpid(), t0.Format(time.RFC3339) })
	reaped, _ := ReapIfStale(j, t0.Add(2*time.Minute))
	if runtime.GOOS != "windows" && reaped {
		t.Fatal("a paused but live worker must not be reaped after 2 minutes")
	}
	if runtime.GOOS == "windows" && !reaped {
		t.Fatal("without a PID check (Windows) the heartbeat alone decides")
	}
	if reaped, _ := ReapIfStale(j, t0.Add(11*time.Minute)); runtime.GOOS != "windows" && !reaped {
		t.Fatal("after 10 minutes without a heartbeat the job is reaped even if the PID exists (PID reuse)")
	}
	j2, _ := Open(dir, "live")
	if j2.M.ReapedPID != os.Getpid() {
		t.Fatalf("reaper must record the reaped pid: %+v", j2.M)
	}
}

func TestReapedWorkerStopsWriting(t *testing.T) {
	dir := t.TempDir()
	j, _ := Create(dir, "w", Options{}, t0)
	var calls int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j.StartHeartbeat(ctx, time.Hour, func() { atomic.AddInt32(&calls, 1) })
	other, _ := Open(dir, "w")
	other.Update(func(m *Manifest) { m.Status, m.Error, m.ReapedPID = "failed", "worker died (pid x)", os.Getpid() })
	if err := j.Update(func(m *Manifest) { m.Status = "running" }); err == nil {
		t.Fatal("a reaped worker's write must be refused")
	}
	j.Update(func(m *Manifest) { m.Status = "done" })
	disk, _ := Open(dir, "w")
	if disk.M.Status != "failed" || disk.M.Error != "worker died (pid x)" {
		t.Fatalf("reaper's verdict was overwritten: %+v", disk.M)
	}
	time.Sleep(20 * time.Millisecond)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("onReaped must fire exactly once, fired %d", calls)
	}
}

func TestReleaseSlotRequiresToken(t *testing.T) {
	dir := t.TempDir()
	Create(dir, "x", Options{}, t0)
	AcquireSlot(dir, "x", "t1", t0)
	ReleaseSlot(dir, "x", "t2")
	if _, err := os.Stat(filepath.Join(dir, ".active")); err != nil {
		t.Fatal("a stale holder of the same job id must not release a relaunched slot")
	}
	ReleaseSlot(dir, "x", "t1")
	if _, err := os.Stat(filepath.Join(dir, ".active")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the token holder must release the slot")
	}
}

func TestOpenWhileAnotherWriterRenames(t *testing.T) {
	dir := t.TempDir()
	j, _ := Create(dir, "busy", Options{}, t0)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 300; i++ {
			j.Update(func(m *Manifest) { m.ClipCount = i })
		}
	}()
	fails := 0
	for i := 0; i < 300; i++ {
		if _, err := Open(dir, "busy"); err != nil {
			fails++
		}
	}
	<-done
	if fails != 0 {
		t.Fatalf("%d of 300 reads failed while a writer was renaming the manifest", fails)
	}
}
