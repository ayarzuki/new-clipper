package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/config"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/media"
	"github.com/ayarzuki/new-clipper/internal/testutil"
)

var tagRe = regexp.MustCompile(`\{[^}]*\}`)

func runFake(t *testing.T, workDir, id, template string, log *bytes.Buffer) *job.Job {
	t.Helper()
	opts := job.Options{Input: id, Fake: true, Template: template, HookVoice: "auto", TargetLen: 45, MaxClips: 10}
	j, err := job.Open(workDir, id)
	if err != nil {
		j, err = job.Create(workDir, id, opts, t0)
		if err != nil {
			t.Fatal(err)
		}
	}
	d, _, err := NewDeps(config.Config{}, opts, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), j, d, ""); err != nil {
		t.Fatalf("run %s: %v\n%s", id, err, log.String())
	}
	return j
}

func TestFakePipelineE2E(t *testing.T) {
	testutil.RequireFFmpeg(t)
	work := t.TempDir()
	var log bytes.Buffer
	j := runFake(t, work, "demo2", "karaoke-classic", &log)

	for _, f := range []string{"source.mp4", "audio.ogg", "asr.json", "transcript.json", "segments.json", "metadata.json", "manifest.json"} {
		if _, err := os.Stat(j.Path(f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	for pattern, want := range map[string]int{"[0-9][0-9]_*.mp4": 3, "[0-9][0-9].srt": 3, "*_poster.jpg": 3, "[0-9][0-9].ass": 3, "*_hook.mp3": 3} {
		m, _ := filepath.Glob(filepath.Join(j.Dir, "clips", pattern))
		if len(m) != want {
			t.Errorf("clips/%s: %d files, want %d", pattern, len(m), want)
		}
	}
	m, _ := job.Open(work, "demo2")
	for _, s := range job.Stages {
		if m.M.Stages[s] != "done" {
			t.Errorf("stage %s = %s", s, m.M.Stages[s])
		}
	}
	if m.M.Status != "done" || m.M.ClipCount != 3 || !m.M.HookVoice {
		t.Fatalf("manifest %+v", m.M)
	}

	r := media.NewRunner(nil)
	mp4s, _ := filepath.Glob(filepath.Join(j.Dir, "clips", "[0-9][0-9]_*.mp4"))
	wantDur := map[string]float64{"01": 35, "02": 41, "03": 55}
	for _, f := range mp4s {
		info, err := r.Probe(context.Background(), f)
		want := wantDur[filepath.Base(f)[:2]]
		if err != nil || info.Width != 1080 || info.Height != 1920 || info.VideoCodec != "h264" || info.AudioCodec != "aac" ||
			info.DurationS < want-0.2 || info.DurationS > want+0.2 {
			t.Errorf("%s: %+v %v", filepath.Base(f), info, err)
		}
	}
	posters, _ := filepath.Glob(filepath.Join(j.Dir, "clips", "*_poster.jpg"))
	for _, p := range posters {
		if info, _ := r.Probe(context.Background(), p); info.Width != 1080 || info.Height != 1920 {
			t.Errorf("poster %s: %+v", filepath.Base(p), info)
		}
	}
	asses, _ := filepath.Glob(filepath.Join(j.Dir, "clips", "[0-9][0-9].ass"))
	for _, a := range asses {
		b, _ := os.ReadFile(a)
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.Contains(line, ",Default,") {
				continue
			}
			text := tagRe.ReplaceAllString(line[strings.LastIndex(line, ",,")+2:], "")
			for _, p := range []string{". ", "? ", "! "} {
				if strings.Contains(text, p) {
					t.Errorf("%s: cue spans a sentence: %q", filepath.Base(a), text)
				}
			}
		}
	}

	var meta map[string]any
	b, _ := os.ReadFile(j.Path("metadata.json"))
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	clips := meta["clips"].([]any)
	keys := strings.Fields("id start end duration duration_s virality_score score caption_template title hook caption hashtags filename srt hook_voice poster")
	for _, c := range clips {
		cm := c.(map[string]any)
		for _, k := range keys {
			if _, ok := cm[k]; !ok {
				t.Errorf("metadata clip missing %q", k)
			}
		}
		if cm["srt"] != fmt.Sprintf("/api/jobs/demo2/srt/%v", cm["id"]) {
			t.Errorf("srt %v", cm["srt"])
		}
	}

	log.Reset()
	runFake(t, work, "demo2", "karaoke-classic", &log)
	if n := strings.Count(log.String(), "skip "); n != 6 {
		t.Fatalf("re-run: %d skips\n%s", n, log.String())
	}

	j2 := runFake(t, work, "demo2b", "bold-pop", &log)
	a1, _ := os.ReadFile(j.Path("clips/01.ass"))
	a2, _ := os.ReadFile(j2.Path("clips/01.ass"))
	style := func(b []byte) string {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "Style: Default,") {
				return l
			}
		}
		return ""
	}
	if style(a1) == "" || style(a1) == style(a2) {
		t.Fatalf("templates must differ:\n%s\n%s", style(a1), style(a2))
	}
}
