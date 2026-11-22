package report

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/job"
)

func TestReportBuild(t *testing.T) {
	work := t.TempDir()
	j, _ := job.Create(work, "j1", job.Options{Input: "talk.mp4"}, time.Now())
	j.Update(func(m *job.Manifest) {
		m.Status, m.DurationS, m.ASRProvider, m.HookVoice = "done", 120.5, "fish", true
		m.Usage = job.Usage{ASRAudioS: 120.5, LLMInputTokens: 900}
		m.Warnings = []string{"w1"}
	})
	meta := Metadata{JobID: "j1", Source: "talk.mp4", DurationS: 120.5, Clips: []MetaClip{{
		ID: 1, Start: 10, End: 40, Duration: 30, DurationS: 30, ViralityScore: 80, Score: 80, CaptionTemplate: "bold-pop",
		Title: "A title", Hook: "Hook", Caption: "Cap", Hashtags: []string{"#a"}, Filename: "clips/01_a_title.mp4",
		SRT: "/api/jobs/j1/srt/1", HookVoice: true, Poster: "clips/01_poster.jpg", Reason: "why",
	}}}
	b, _ := json.Marshal(meta)
	os.WriteFile(j.Path("metadata.json"), b, 0o644)

	r, err := Build(j)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || r.Status != "done" || r.ASRProvider != "fish" || !r.HookVoice || r.Usage.LLMInputTokens != 900 || r.Warnings[0] != "w1" {
		t.Fatalf("%+v", r)
	}
	c := r.Clips[0]
	if !filepath.IsAbs(c.File) || !strings.HasSuffix(filepath.ToSlash(c.File), "j1/clips/01_a_title.mp4") ||
		!strings.HasSuffix(filepath.ToSlash(c.SRT), "clips/01.srt") || !strings.HasSuffix(filepath.ToSlash(c.Poster), "clips/01_poster.jpg") {
		t.Fatalf("paths %+v", c)
	}
	if c.DurationS != 30 || c.Reason != "why" || !filepath.IsAbs(r.WorkDir) {
		t.Fatalf("%+v / %s", c, r.WorkDir)
	}
}

func TestReportBuildRunningJobHasNoClips(t *testing.T) {
	j, _ := job.Create(t.TempDir(), "j2", job.Options{}, time.Now())
	r, err := Build(j)
	if err != nil || r.Clips == nil || len(r.Clips) != 0 || r.Status != "queued" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestReportError(t *testing.T) {
	got := Error("j1", apperr.HTTP("fish", 401, []byte("nope")))
	b, _ := json.Marshal(got)
	var m map[string]any
	json.Unmarshal(b, &m)
	e := m["error"].(map[string]any)
	if m["ok"] != false || m["job_id"] != "j1" || e["code"] != "provider_error" || e["http_status"] != float64(401) {
		t.Fatalf("%s", b)
	}
	b, _ = json.Marshal(Error("", errors.New("boom")))
	if !strings.Contains(string(b), `"code":"internal"`) || strings.Contains(string(b), "job_id") {
		t.Fatalf("%s", b)
	}
}
