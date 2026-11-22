package cli

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/captions"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/naming"
	"github.com/ayarzuki/new-clipper/internal/pipeline"
	"github.com/ayarzuki/new-clipper/internal/report"
	"github.com/ayarzuki/new-clipper/internal/web"
)

const heartbeatEvery = 15 * time.Second

// prepared is a validated job request whose slot is held.
type prepared struct {
	j         *job.Job
	deps      pipeline.Deps
	workDir   string
	fromStage string
}

func idFor(input string, fake bool, now time.Time) string {
	if fake {
		return input
	}
	if pipeline.IsURL(input) {
		s := strings.TrimPrefix(strings.TrimPrefix(input, "https://"), "http://")
		return naming.JobID(strings.TrimPrefix(s, "www."), now)
	}
	return naming.JobID(strings.TrimSuffix(filepath.Base(input), filepath.Ext(input)), now)
}

// prepare validates input and keys before anything is written, then takes
// the active slot and creates (or reopens) the job.
func prepare(e env, args []string, name string) (*prepared, error) {
	fs := newFlags(name)
	f := addRunFlags(fs, e.cfg)
	pos, err := ParseInterspersed(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) != 1 {
		return nil, apperr.New(apperr.BadInput, "%s needs exactly one input: a URL, a video file, or --fake <name>", name)
	}
	input := pos[0]
	if !f.fake && !pipeline.IsURL(input) {
		abs, _ := filepath.Abs(input)
		if st, serr := os.Stat(abs); serr != nil || st.IsDir() {
			return nil, apperr.New(apperr.BadInput, "input file not found: %s", input)
		}
		input = abs
	}
	workDir, _ := filepath.Abs(f.workDir)
	now := time.Now()
	id := f.jobID
	if id == "" {
		id = idFor(input, f.fake, now)
	}
	opts := job.Options{Input: input, Fake: f.fake, ASR: f.asr, Lang: f.lang, Template: f.template, TargetLen: f.targetLen,
		MaxClips: f.maxClips, HookVoice: f.hookVoice, VoiceID: f.voice, Cookies: f.cookie}
	existing, oerr := job.Open(workDir, id)
	if oerr == nil {
		opts = existing.Snapshot().Options
	}
	deps, warnings, err := pipeline.NewDeps(e.cfg, opts, e.stderr)
	if err != nil {
		return nil, err
	}
	if err := job.AcquireSlot(workDir, id, now); err != nil {
		return nil, err
	}
	p := &prepared{j: existing, deps: deps, workDir: workDir, fromStage: f.fromStage}
	if p.j == nil {
		if p.j, err = job.Create(workDir, id, opts, now); err != nil {
			job.ReleaseSlot(workDir, id)
			return nil, err
		}
	} else {
		warnings = append(warnings, "job exists: resuming with stored options")
	}
	if warnings == nil {
		warnings = []string{}
	}
	p.j.Update(func(m *job.Manifest) { m.Warnings = warnings })
	return p, nil
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func execute(e env, j *job.Job, d pipeline.Deps, workDir, fromStage string) int {
	ctx, cancel := signalContext()
	defer cancel()
	defer job.ReleaseSlot(workDir, j.M.JobID)
	j.StartHeartbeat(ctx, heartbeatEvery)
	if err := pipeline.Run(ctx, j, d, fromStage); err != nil {
		return e.fail(j.M.JobID, err)
	}
	r, err := report.Build(j)
	if err != nil {
		return e.fail(j.M.JobID, err)
	}
	e.emit(r)
	return 0
}

func cmdRun(e env, args []string) int {
	p, err := prepare(e, args, "run")
	if err != nil {
		return e.fail("", err)
	}
	return execute(e, p.j, p.deps, p.workDir, p.fromStage)
}

func cmdStart(e env, args []string) int {
	p, err := prepare(e, args, "start")
	if err != nil {
		return e.fail("", err)
	}
	id := p.j.M.JobID
	pid, err := Spawn(exe(), p.workDir, id)
	if err != nil {
		job.ReleaseSlot(p.workDir, id)
		p.j.Update(func(m *job.Manifest) { m.Status, m.Error = "failed", "could not start worker: "+err.Error() })
		return e.fail(id, apperr.New(apperr.Internal, "could not start worker: %v", err))
	}
	dir, _ := filepath.Abs(p.j.Dir)
	e.emit(map[string]any{"ok": true, "job_id": id, "status": "queued", "work_dir": dir,
		"log": filepath.Join(dir, "run.log"), "pid": pid, "warnings": p.j.Snapshot().Warnings})
	return 0
}

func openJob(e env, args []string, name string) (*job.Job, string, *flagSetExtras, error) {
	fs := newFlags(name)
	x := &flagSetExtras{}
	workDir := addWorkDir(fs, e.cfg)
	fs.StringVar(&x.fromStage, "from-stage", "", "")
	fs.DurationVar(&x.timeout, "timeout", 300*time.Second, "")
	pos, err := ParseInterspersed(fs, args)
	if err != nil {
		return nil, "", nil, err
	}
	if len(pos) != 1 {
		return nil, "", nil, apperr.New(apperr.BadInput, "%s needs exactly one job id", name)
	}
	wd, _ := filepath.Abs(*workDir)
	j, err := job.Open(wd, pos[0])
	return j, wd, x, err
}

type flagSetExtras struct {
	fromStage string
	timeout   time.Duration
}

func cmdResume(e env, args []string) int {
	j, wd, x, err := openJob(e, args, "resume")
	if err != nil {
		return e.fail("", err)
	}
	d, warnings, err := pipeline.NewDeps(e.cfg, j.Snapshot().Options, e.stderr)
	if err != nil {
		ae := apperr.As(err)
		j.Update(func(m *job.Manifest) { m.Status, m.Error, m.ErrorInfo = "failed", ae.Message, ae })
		job.ReleaseSlot(wd, j.M.JobID)
		return e.fail(j.M.JobID, err)
	}
	if err := job.AcquireSlot(wd, j.M.JobID, time.Now()); err != nil {
		return e.fail(j.M.JobID, err)
	}
	if len(warnings) > 0 {
		j.Update(func(m *job.Manifest) { m.Warnings = warnings })
	}
	return execute(e, j, d, wd, x.fromStage)
}

func cmdStatus(e env, args []string) int {
	j, _, _, err := openJob(e, args, "status")
	if err != nil {
		return e.fail("", err)
	}
	job.ReapIfStale(j, time.Now())
	r, err := report.Build(j)
	if err != nil {
		return e.fail(j.M.JobID, err)
	}
	e.emit(r)
	return 0
}

func failedJobError(m job.Manifest) error {
	if m.ErrorInfo != nil {
		return m.ErrorInfo
	}
	return apperr.New(apperr.Internal, "%s", m.Error)
}

func cmdWait(e env, args []string) int {
	j, wd, x, err := openJob(e, args, "wait")
	if err != nil {
		return e.fail("", err)
	}
	id := j.M.JobID
	deadline := time.Now().Add(x.timeout)
	for {
		job.ReapIfStale(j, time.Now())
		m := j.Snapshot()
		switch m.Status {
		case "done":
			r, _ := report.Build(j)
			e.emit(r)
			return 0
		case "failed":
			return e.fail(id, failedJobError(m))
		}
		if !time.Now().Before(deadline) {
			ae := apperr.New(apperr.StillRunning, "job %s is still %s after %s", id, m.Status, x.timeout)
			ae.Retryable, ae.Hint = true, "call wait again"
			out := report.Error(id, ae)
			out["status"], out["progress"], out["stages"] = m.Status, m.Progress, m.Stages
			e.emit(out)
			return apperr.ExitCode(ae)
		}
		time.Sleep(min(pollInterval, time.Until(deadline)+time.Millisecond))
		if j, err = job.Open(wd, id); err != nil {
			return e.fail(id, err)
		}
	}
}

func cmdList(e env, args []string) int {
	fs := newFlags("list")
	workDir := addWorkDir(fs, e.cfg)
	if _, err := ParseInterspersed(fs, args); err != nil {
		return e.fail("", err)
	}
	ms, err := job.List(*workDir)
	if err != nil {
		return e.fail("", err)
	}
	jobs := []map[string]any{}
	for _, m := range ms {
		jobs = append(jobs, map[string]any{"job_id": m.JobID, "status": m.Status, "source": m.Source,
			"created": m.Created, "clip_count": m.ClipCount})
	}
	e.emit(map[string]any{"ok": true, "jobs": jobs})
	return 0
}

func removeCounted(path string) int64 {
	var n int64
	filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			n += info.Size()
		}
		return nil
	})
	if os.RemoveAll(path) != nil {
		return 0
	}
	return n
}

// cleanJob frees the downloaded source and audio of a finished job. A user's
// own input file (outside the job dir) is never touched.
func cleanJob(j *job.Job) int64 {
	dir, _ := filepath.Abs(j.Dir)
	freed := removeCounted(j.Path("audio.ogg")) + removeCounted(j.Path("asr_chunks"))
	if src := j.Snapshot().SourcePath; src != "" {
		if rel, err := filepath.Rel(dir, src); err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
			freed += removeCounted(src)
		}
	}
	return freed
}

func cmdClean(e env, args []string) int {
	fs := newFlags("clean")
	workDir := addWorkDir(fs, e.cfg)
	done := fs.Bool("done", false, "clean every finished job")
	pos, err := ParseInterspersed(fs, args)
	if err != nil {
		return e.fail("", err)
	}
	wd, _ := filepath.Abs(*workDir)
	var ids []string
	switch {
	case *done && len(pos) == 0:
		ms, _ := job.List(wd)
		for _, m := range ms {
			if m.Status == "done" {
				ids = append(ids, m.JobID)
			}
		}
	case !*done && len(pos) == 1:
		ids = pos
	default:
		return e.fail("", apperr.New(apperr.BadInput, "clean needs a job id or --done"))
	}
	cleaned := []map[string]any{}
	for _, id := range ids {
		j, err := job.Open(wd, id)
		if err != nil {
			return e.fail(id, err)
		}
		if j.Snapshot().Active() {
			return e.fail(id, apperr.New(apperr.Busy, "job %s is still %s", id, j.M.Status))
		}
		cleaned = append(cleaned, map[string]any{"job_id": id, "freed_bytes": cleanJob(j)})
	}
	e.emit(map[string]any{"ok": true, "cleaned": cleaned})
	return 0
}

func cmdTemplates(e env, args []string) int {
	ts, err := captions.LoadTemplates(web.TemplatesJSON)
	if err != nil {
		return e.fail("", err)
	}
	out := []map[string]string{}
	for _, t := range ts {
		out = append(out, map[string]string{"id": t.ID, "name": t.Name, "effect": t.ASS.Effect})
	}
	e.emit(map[string]any{"ok": true, "templates": out})
	return 0
}

func cmdVersion(e env, args []string) int {
	e.emit(map[string]any{"ok": true, "version": Version})
	return 0
}
