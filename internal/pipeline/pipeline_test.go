package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/asr"
	"github.com/ayarzuki/new-clipper/internal/config"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/media"
	"github.com/ayarzuki/new-clipper/internal/testutil"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

var t0 = time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)

type stubASR struct {
	calls int
	res   asr.Result
	err   error
}

func (s *stubASR) Name() string             { return "stub" }
func (s *stubASR) MaxChunkSeconds() float64 { return 1e9 }
func (s *stubASR) Transcribe(context.Context, string, string) (asr.Result, error) {
	s.calls++
	return s.res, s.err
}

type stubLLM struct {
	raw   []llm.RawClip
	usage llm.Usage
}

func (s stubLLM) Select(context.Context, []transcript.Sentence, llm.SelectOptions) ([]llm.RawClip, llm.Usage, error) {
	return s.raw, s.usage, nil
}

type stubTTS struct{ calls int }

func (s *stubTTS) Synthesize(context.Context, string, string) (int, error) { s.calls++; return 0, nil }

func newJob(t *testing.T, opts job.Options, done ...string) *job.Job {
	t.Helper()
	j, err := job.Create(t.TempDir(), "j1", opts, t0)
	if err != nil {
		t.Fatal(err)
	}
	j.Update(func(m *job.Manifest) {
		for _, s := range done {
			m.Stages[s] = "done"
		}
	})
	return j
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveHookVoice(t *testing.T) {
	withKey := config.Config{FishAPIKey: "k"}
	cases := []struct {
		mode    string
		fake    bool
		cfg     config.Config
		on      bool
		warning string
		errCode apperr.Code
	}{
		{"off", false, withKey, false, "", ""},
		{"on", false, withKey, true, "", ""},
		{"on", false, config.Config{}, false, "", apperr.Config},
		{"on", true, config.Config{}, true, "", ""},
		{"auto", true, config.Config{}, true, "", ""},
		{"auto", false, withKey, true, "", ""},
		{"auto", false, config.Config{}, false, "hook voice off: FISH_API_KEY not set", ""},
		{"", false, config.Config{}, false, "hook voice off: FISH_API_KEY not set", ""},
		{"loud", false, withKey, false, "", apperr.BadInput},
	}
	for i, c := range cases {
		on, warn, err := ResolveHookVoice(job.Options{HookVoice: c.mode, Fake: c.fake}, c.cfg)
		if c.errCode != "" {
			if apperr.As(err).Code != c.errCode {
				t.Errorf("case %d: want %s error, got %v", i, c.errCode, err)
			}
			continue
		}
		if err != nil || on != c.on || warn != c.warning {
			t.Errorf("case %d: on=%v warn=%q err=%v", i, on, warn, err)
		}
	}
}

func TestNewDepsMissingKeys(t *testing.T) {
	_, _, err := NewDeps(config.Config{DeepSeekAPIKey: "d"}, job.Options{ASR: "fish", HookVoice: "off"}, nil)
	if e := apperr.As(err); e.Code != apperr.Config || !strings.Contains(e.Message, "FISH_API_KEY") {
		t.Fatalf("%+v", e)
	}
	_, _, err = NewDeps(config.Config{FishAPIKey: "f"}, job.Options{ASR: "fish"}, nil)
	if e := apperr.As(err); e.Code != apperr.Config || !strings.Contains(e.Message, "DEEPSEEK_API_KEY") {
		t.Fatalf("%+v", e)
	}
	_, _, err = NewDeps(config.Config{DeepSeekAPIKey: "d"}, job.Options{ASR: "groq", HookVoice: "off"}, nil)
	if e := apperr.As(err); !strings.Contains(e.Message, "GROQ_API_KEY") {
		t.Fatalf("%+v", e)
	}
	d, warns, err := NewDeps(config.Config{}, job.Options{Fake: true}, nil)
	if err != nil || !d.HookVoice || d.ASR.Name() != "fake" || len(warns) != 0 {
		t.Fatalf("fake deps: %+v %v %v", d, warns, err)
	}
	d, warns, err = NewDeps(config.Config{GroqAPIKey: "g", DeepSeekAPIKey: "d"}, job.Options{ASR: "groq"}, nil)
	if err != nil || d.HookVoice || len(warns) != 1 || d.ASR.Name() != "groq" {
		t.Fatalf("groq deps: %+v %v %v", d, warns, err)
	}
}

func TestASRStageNoAudioIsNoSpeech(t *testing.T) {
	j := newJob(t, job.Options{ASR: "fish"}, "ingest")
	s := &stubASR{}
	err := Run(context.Background(), j, Deps{ASR: s}, "")
	if e := apperr.As(err); e.Code != apperr.NoSpeech || e.Stage != "asr" || s.calls != 0 {
		t.Fatalf("err=%+v calls=%d", e, s.calls)
	}
}

func TestRunRecordsFailure(t *testing.T) {
	j := newJob(t, job.Options{ASR: "fish"}, "ingest")
	j.Update(func(m *job.Manifest) { m.HasAudio, m.DurationS = true, 10 })
	os.WriteFile(j.Path("audio.ogg"), []byte("x"), 0o644)
	s := &stubASR{err: apperr.HTTP("fish", 401, []byte(`{"message":"bad key"}`))}
	if err := Run(context.Background(), j, Deps{ASR: s}, ""); err == nil {
		t.Fatal("want error")
	}
	m, _ := job.Open(filepath.Dir(j.Dir), "j1")
	if m.M.Status != "failed" || m.M.Stages["asr"] != "failed" || m.M.Stages["normalize"] != "pending" {
		t.Fatalf("%+v", m.M)
	}
	if !strings.Contains(m.M.Error, "fish HTTP 401") || m.M.ErrorInfo == nil || m.M.ErrorInfo.Stage != "asr" || m.M.ErrorInfo.HTTPStatus != 401 {
		t.Fatalf("error %q info %+v", m.M.Error, m.M.ErrorInfo)
	}
}

func TestRunSkipsDoneStagesAndFromStage(t *testing.T) {
	ran := []string{}
	orig := stageFuncs
	t.Cleanup(func() { stageFuncs = orig })
	stageFuncs = map[string]stageFunc{}
	for _, s := range job.Stages {
		stageFuncs[s] = func(context.Context, *job.Job, Deps) error { ran = append(ran, s); return nil }
	}
	j := newJob(t, job.Options{}, job.Stages...)
	var log bytes.Buffer
	if err := Run(context.Background(), j, Deps{Log: &log}, ""); err != nil || len(ran) != 0 {
		t.Fatalf("err=%v ran=%v", err, ran)
	}
	if n := strings.Count(log.String(), "skip "); n != 6 || !strings.Contains(log.String(), "skip render (already done)") {
		t.Fatalf("log: %s", log.String())
	}
	if err := Run(context.Background(), j, Deps{Log: &log}, "render"); err != nil || strings.Join(ran, ",") != "render,package" {
		t.Fatalf("from-stage ran %v err %v", ran, err)
	}
	if j.Snapshot().Status != "done" {
		t.Fatalf("status %s", j.Snapshot().Status)
	}
	if err := Run(context.Background(), j, Deps{}, "nope"); apperr.As(err).Code != apperr.BadInput {
		t.Fatalf("bad from-stage: %v", err)
	}
}

var sents = []transcript.Sentence{
	{Start: 0, End: 10, Text: "One.", Words: []transcript.Word{{Word: "One.", Start: 0, End: 1}}},
	{Start: 10, End: 20, Text: "Two.", Words: []transcript.Word{{Word: "Two.", Start: 10, End: 11}}},
	{Start: 20, End: 40, Text: "Three.", Words: []transcript.Word{{Word: "Three.", Start: 20, End: 21}}},
}

func TestSelectStageWritesValidatedSegments(t *testing.T) {
	j := newJob(t, job.Options{MaxClips: 10, TargetLen: 30}, "ingest", "asr", "normalize")
	j.Update(func(m *job.Manifest) { m.DurationS = 40 })
	writeJSONFile(t, j.Path("transcript.json"), sents)
	d := Deps{LLM: stubLLM{raw: []llm.RawClip{{Start: 0, End: 5, ViralityScore: 90}, {Start: 10, End: 40, ViralityScore: 70, Title: "ok"}},
		usage: llm.Usage{InputTokens: 100, OutputTokens: 20}}}
	if err := selectStage(context.Background(), j, d); err != nil {
		t.Fatal(err)
	}
	var clips []llm.Clip
	b, _ := os.ReadFile(j.Path("segments.json"))
	json.Unmarshal(b, &clips)
	if len(clips) != 1 || clips[0].Title != "ok" {
		t.Fatalf("%+v", clips)
	}
	if u := j.Snapshot().Usage; u.LLMInputTokens != 100 || u.LLMOutputTokens != 20 {
		t.Fatalf("usage %+v", u)
	}
	d.LLM = stubLLM{raw: []llm.RawClip{{Start: 0, End: 5}}}
	if err := selectStage(context.Background(), j, d); apperr.As(err).Code != apperr.Provider {
		t.Fatalf("no usable clips must be a provider error, got %v", err)
	}
}

func TestIngestLocalFileNoCopy(t *testing.T) {
	testutil.RequireFFmpeg(t)
	ctx := context.Background()
	r := media.NewRunner(nil)
	src := filepath.Join(t.TempDir(), "outside.mp4")
	if err := r.SynthFakeSource(ctx, src, 10); err != nil {
		t.Fatal(err)
	}
	j := newJob(t, job.Options{Input: src})
	if err := ingest(ctx, j, Deps{Media: r}); err != nil {
		t.Fatal(err)
	}
	m := j.Snapshot()
	if _, err := os.Stat(j.Path("source.mp4")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("local input must not be copied")
	}
	if !filepath.IsAbs(m.SourcePath) || m.DurationS < 9.9 || m.DurationS > 10.1 || !m.HasAudio || m.Vertical {
		t.Fatalf("%+v", m)
	}
	if _, err := os.Stat(j.Path("audio.ogg")); err != nil {
		t.Fatal("audio.ogg missing")
	}
	j2 := newJob(t, job.Options{Input: filepath.Join(t.TempDir(), "missing.mp4")})
	if err := ingest(ctx, j2, Deps{Media: r}); apperr.As(err).Code != apperr.BadInput {
		t.Fatalf("missing input: %v", err)
	}
}

func TestRenderReusesCachedHookVoice(t *testing.T) {
	testutil.RequireFFmpeg(t)
	ctx := context.Background()
	r := media.NewRunner(nil)
	j := newJob(t, job.Options{Template: "karaoke-classic"}, "ingest", "asr", "normalize", "select")
	src, _ := filepath.Abs(j.Path("source.mp4"))
	if err := r.SynthFakeSource(ctx, src, 20); err != nil {
		t.Fatal(err)
	}
	j.Update(func(m *job.Manifest) { m.SourcePath, m.HasAudio, m.DurationS = src, true, 20 })
	writeJSONFile(t, j.Path("transcript.json"), sents)
	writeJSONFile(t, j.Path("segments.json"), []llm.Clip{{ID: 1, StartS: 2, EndS: 18, Title: "Cached hook", Hook: "Hi there"}})
	if err := r.SynthTone(ctx, j.Path("clips/01_hook.mp3"), 2); err != nil {
		t.Fatal(err)
	}
	tts := &stubTTS{}
	d, _, _ := NewDeps(config.Config{}, job.Options{Fake: true}, nil)
	d.TTS = tts
	os.WriteFile(j.Path("clips/01_hook.key"), []byte(hookCacheKey(d, "Hi there")), 0o644)
	if err := render(ctx, j, d); err != nil {
		t.Fatal(err)
	}
	if tts.calls != 0 {
		t.Fatalf("cached hook voice must be reused, TTS called %d times", tts.calls)
	}
	for _, f := range []string{"clips/01_cached_hook.mp4", "clips/01.ass", "clips/01.srt", "clips/01_poster.jpg"} {
		if _, err := os.Stat(j.Path(f)); err != nil {
			t.Fatalf("%s missing", f)
		}
	}
	ass, _ := os.ReadFile(j.Path("clips/01.ass"))
	if !strings.Contains(string(ass), "Style: Default,Liberation Sans,") || !strings.Contains(string(ass), "0:00:00.00,0:00:03.00,Hook") {
		t.Fatalf("ass header/hook window:\n%s", string(ass)[:700])
	}
}

type copyTTS struct {
	src   string
	calls int
}

func (c *copyTTS) Synthesize(_ context.Context, _ string, dst string) (int, error) {
	c.calls++
	b, err := os.ReadFile(c.src)
	if err != nil {
		return 0, err
	}
	return 3, os.WriteFile(dst, b, 0o644)
}

func TestRenderRegeneratesHookWhenHookChanges(t *testing.T) {
	testutil.RequireFFmpeg(t)
	ctx := context.Background()
	r := media.NewRunner(nil)
	j := newJob(t, job.Options{Template: "karaoke-classic"}, "ingest", "asr", "normalize", "select")
	src, _ := filepath.Abs(j.Path("source.mp4"))
	if err := r.SynthFakeSource(ctx, src, 20); err != nil {
		t.Fatal(err)
	}
	j.Update(func(m *job.Manifest) { m.SourcePath, m.HasAudio, m.DurationS = src, true, 20 })
	writeJSONFile(t, j.Path("transcript.json"), sents)
	writeJSONFile(t, j.Path("segments.json"), []llm.Clip{{ID: 1, StartS: 2, EndS: 18, Title: "New", Hook: "Brand new hook"}})
	tone := filepath.Join(t.TempDir(), "tone.mp3")
	r.SynthTone(ctx, tone, 2)
	r.SynthTone(ctx, j.Path("clips/01_hook.mp3"), 2)
	d, _, _ := NewDeps(config.Config{}, job.Options{Fake: true}, nil)
	os.WriteFile(j.Path("clips/01_hook.key"), []byte(hookCacheKey(d, "Old hook from a previous selection")), 0o644)
	tts := &copyTTS{src: tone}
	d.TTS = tts
	if err := render(ctx, j, d); err != nil {
		t.Fatal(err)
	}
	if tts.calls != 1 {
		t.Fatalf("a changed hook must be re-voiced, TTS called %d times", tts.calls)
	}
	if b, _ := os.ReadFile(j.Path("clips/01_hook.key")); string(b) != hookCacheKey(d, "Brand new hook") {
		t.Fatalf("cache key not updated: %q", b)
	}
	if k1, k2 := hookCacheKey(Deps{VoiceKey: "s2.1-pro|v1"}, "x"), hookCacheKey(Deps{VoiceKey: "s2.1-pro|v2"}, "x"); k1 == k2 {
		t.Fatal("a different voice must change the cache key")
	}
}

func TestNewDepsAutoASR(t *testing.T) {
	cases := []struct {
		cfg  config.Config
		want string
		hook bool
	}{
		{config.Config{FishAPIKey: "f", DeepSeekAPIKey: "d"}, "fish", true},
		{config.Config{GroqAPIKey: "g", DeepSeekAPIKey: "d"}, "groq", false},
		{config.Config{DeepSeekAPIKey: "d", WhisperModel: "small-q5_1", ModelsDir: "models"}, "local", false},
	}
	for _, c := range cases {
		d, warns, err := NewDeps(c.cfg, job.Options{ASR: "auto", HookVoice: "auto"}, nil)
		if err != nil || d.ASR.Name() != c.want || d.HookVoice != c.hook {
			t.Fatalf("%s: asr=%v hook=%v err=%v", c.want, d.ASR, d.HookVoice, err)
		}
		if c.want == "local" && !strings.Contains(strings.Join(warns, " "), "Whisper") {
			t.Fatalf("local fallback must warn: %v", warns)
		}
	}
	d, _, err := NewDeps(config.Config{DeepSeekAPIKey: "d"}, job.Options{ASR: "local", HookVoice: "off"}, nil)
	if err != nil || d.ASR.Name() != "local" {
		t.Fatalf("explicit local: %v %v", d.ASR, err)
	}
}

func TestSplitLayoutWithManualFacecam(t *testing.T) {
	testutil.RequireFFmpeg(t)
	ctx := context.Background()
	r := media.NewRunner(nil)
	src := filepath.Join(t.TempDir(), "stream.mp4")
	if err := r.SynthFakeSource(ctx, src, 20); err != nil {
		t.Fatal(err)
	}
	j := newJob(t, job.Options{Input: src, Layout: "auto", Facecam: "0.75,0.6,0.25,0.4", Template: "karaoke-classic"})
	d, _, _ := NewDeps(config.Config{}, job.Options{Fake: true}, nil)
	d.HookVoice = false
	if err := ingest(ctx, j, d); err != nil {
		t.Fatal(err)
	}
	m := j.Snapshot()
	if m.Layout != "split" || m.Facecam == nil || *m.Facecam != (media.Box{X: 960, Y: 432, W: 320, H: 288}) || m.SrcW != 1280 || m.SrcH != 720 {
		t.Fatalf("manifest layout %q facecam %+v src %dx%d", m.Layout, m.Facecam, m.SrcW, m.SrcH)
	}
	j.Update(func(m *job.Manifest) {
		m.Stages["ingest"], m.Stages["asr"], m.Stages["normalize"], m.Stages["select"] = "done", "done", "done", "done"
	})
	writeJSONFile(t, j.Path("transcript.json"), sents)
	writeJSONFile(t, j.Path("segments.json"), []llm.Clip{{ID: 1, StartS: 2, EndS: 18, Title: "Split", Hook: "Top and bottom"}})
	if err := render(ctx, j, d); err != nil {
		t.Fatal(err)
	}
	out, _ := filepath.Glob(j.Path("clips/01_*.mp4"))
	info, err := r.Probe(ctx, out[0])
	if err != nil || info.Width != 1080 || info.Height != 1920 {
		t.Fatalf("%+v %v", info, err)
	}
	ass, _ := os.ReadFile(j.Path("clips/01.ass"))
	if !strings.Contains(string(ass), ",40,40,780,1\n") {
		t.Fatal("split layout must put captions on the seam (MarginV 780)")
	}
	if !strings.Contains(string(ass), "Two.") {
		t.Fatal("without a speaker labeller every line is captioned")
	}
	d.Speech = &stubSpeech{other: []int{0}, ok: true}
	if err := render(ctx, j, d); err != nil {
		t.Fatal(err)
	}
	ass, _ = os.ReadFile(j.Path("clips/01.ass"))
	srt, _ := os.ReadFile(j.Path("clips/01.srt"))
	if strings.Contains(string(ass), "Two.") || strings.Contains(string(srt), "Two.") {
		t.Fatalf("a line the labeller marks as not the streamer must leave the captions:\n%s", srt)
	}
}

func TestLayoutCenterAndFakeSkipDetection(t *testing.T) {
	testutil.RequireFFmpeg(t)
	ctx := context.Background()
	r := media.NewRunner(nil)
	src := filepath.Join(t.TempDir(), "s.mp4")
	r.SynthFakeSource(ctx, src, 8)
	for _, layout := range []string{"center", "auto"} {
		j := newJob(t, job.Options{Input: src, Layout: layout})
		if err := ingest(ctx, j, Deps{Media: r}); err != nil {
			t.Fatal(err)
		}
		if m := j.Snapshot(); m.Layout != "center" || m.Facecam != nil {
			t.Fatalf("%s: a video without a facecam must use the center crop: %q %+v", layout, m.Layout, m.Facecam)
		}
	}
	j := newJob(t, job.Options{Input: src, Layout: "split"})
	ingest(ctx, j, Deps{Media: r})
	if m := j.Snapshot(); m.Layout != "center" || !strings.Contains(strings.Join(m.Warnings, " "), "no facecam") {
		t.Fatalf("forced split without a facecam must fall back with a warning: %q %v", m.Layout, m.Warnings)
	}
}

func TestRenderResolvesLayoutForOlderJobs(t *testing.T) {
	testutil.RequireFFmpeg(t)
	ctx := context.Background()
	r := media.NewRunner(nil)
	src := filepath.Join(t.TempDir(), "old.mp4")
	if err := r.SynthFakeSource(ctx, src, 20); err != nil {
		t.Fatal(err)
	}
	// A job ingested before layouts existed: no layout/src size in the manifest.
	j := newJob(t, job.Options{Input: src, Facecam: "0.75,0.6,0.25,0.4"}, "ingest", "asr", "normalize", "select")
	j.Update(func(m *job.Manifest) { m.SourcePath, m.HasAudio, m.DurationS = src, true, 20 })
	writeJSONFile(t, j.Path("transcript.json"), sents)
	writeJSONFile(t, j.Path("segments.json"), []llm.Clip{{ID: 1, StartS: 2, EndS: 12, Title: "Old", Hook: ""}})
	d, _, _ := NewDeps(config.Config{}, job.Options{Fake: true}, nil)
	if err := render(ctx, j, d); err != nil {
		t.Fatal(err)
	}
	if m := j.Snapshot(); m.Layout != "split" || m.Facecam == nil || m.SrcW != 1280 {
		t.Fatalf("render must resolve the layout of an older job: %q %+v %d", m.Layout, m.Facecam, m.SrcW)
	}
	if ass, _ := os.ReadFile(j.Path("clips/01.ass")); !strings.Contains(string(ass), ",40,40,780,1\n") {
		t.Fatal("captions not on the seam")
	}
}

func TestSelectClearsOldClipOutputs(t *testing.T) {
	j := newJob(t, job.Options{MaxClips: 5}, "ingest", "asr", "normalize")
	j.Update(func(m *job.Manifest) { m.DurationS = 40 })
	writeJSONFile(t, j.Path("transcript.json"), sents)
	for _, f := range []string{"01_old_title.mp4", "01.ass", "01.srt", "01_poster.jpg", "01_hook.mp3", "01_hook.key"} {
		os.WriteFile(j.Path("clips/"+f), []byte("x"), 0o644)
	}
	d := Deps{LLM: stubLLM{raw: []llm.RawClip{{Start: 10, End: 40, ViralityScore: 70, Title: "new"}}}}
	if err := selectStage(context.Background(), j, d); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"01_old_title.mp4", "01.ass", "01.srt", "01_poster.jpg"} {
		if _, err := os.Stat(j.Path("clips/" + gone)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stale %s must be removed when clips are re-picked", gone)
		}
	}
	for _, kept := range []string{"01_hook.mp3", "01_hook.key"} {
		if _, err := os.Stat(j.Path("clips/" + kept)); err != nil {
			t.Fatalf("hook voice cache %s must be kept (it is keyed by text)", kept)
		}
	}
}

func TestRenderFallsBackToCenterWhenClipHasNoFace(t *testing.T) {
	testutil.RequireFFmpeg(t)
	ctx := context.Background()
	r := media.NewRunner(nil)
	src := filepath.Join(t.TempDir(), "noface.mp4")
	if err := r.SynthFakeSource(ctx, src, 20); err != nil {
		t.Fatal(err)
	}
	// Video-level detection found a facecam, but this clip has no face.
	j := newJob(t, job.Options{Input: src, Layout: "auto"}, "ingest", "asr", "normalize", "select")
	j.Update(func(m *job.Manifest) {
		m.SourcePath, m.HasAudio, m.DurationS = src, true, 20
		m.Layout, m.SrcW, m.SrcH, m.Facecam = "split", 1280, 720, &media.Box{X: 938, Y: 454, W: 342, H: 266}
	})
	writeJSONFile(t, j.Path("transcript.json"), sents)
	writeJSONFile(t, j.Path("segments.json"), []llm.Clip{{ID: 1, StartS: 2, EndS: 12, Title: "No face"}})
	d, _, _ := NewDeps(config.Config{}, job.Options{Fake: true}, nil)
	if err := render(ctx, j, d); err != nil {
		t.Fatal(err)
	}
	ass, _ := os.ReadFile(j.Path("clips/01.ass"))
	if strings.Contains(string(ass), ",40,40,780,1\n") || !strings.Contains(string(ass), ",40,40,520,1\n") {
		t.Fatal("a clip without a face must use the center crop and the template caption margin")
	}
	if _, err := os.Stat(j.Path("clips/01.track.json")); err != nil {
		t.Fatal("the per-clip track result must be cached")
	}
	out, _ := filepath.Glob(j.Path("clips/01_*.mp4"))
	if info, _ := r.Probe(ctx, out[0]); info.Width != 1080 || info.Height != 1920 {
		t.Fatalf("%+v", info)
	}
}
