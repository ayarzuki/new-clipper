package pipeline

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/captions"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/report"
	"github.com/ayarzuki/new-clipper/internal/timecode"
)

// packageStage writes metadata.json in ai-clipper's shape (the UI contract).
func packageStage(ctx context.Context, j *job.Job, d Deps) error {
	m := j.Snapshot()
	var clips []llm.Clip
	if err := readJSON(j.Path("segments.json"), &clips); err != nil {
		return err
	}
	tpl := captions.Find(d.Templates, m.Options.Template).ID
	meta := report.Metadata{JobID: m.JobID, Source: m.Source, DurationS: m.DurationS, Clips: []report.MetaClip{}}
	for _, c := range clips {
		hookFile := j.Path(fmt.Sprintf("clips/%02d_hook.mp3", c.ID))
		_, err := os.Stat(hookFile)
		dur := c.EndS - c.StartS
		tags := c.Hashtags
		if tags == nil {
			tags = []string{}
		}
		meta.Clips = append(meta.Clips, report.MetaClip{
			ID: c.ID, Start: c.StartS, End: c.EndS, Duration: int(math.RoundToEven(dur)), DurationS: timecode.Round2(dur),
			ViralityScore: c.ViralityScore, Score: c.ViralityScore, CaptionTemplate: tpl,
			Title: c.Title, Hook: c.Hook, Caption: c.Caption, Hashtags: tags,
			Filename: clipFile(c), SRT: fmt.Sprintf("/api/jobs/%s/srt/%d", m.JobID, c.ID),
			HookVoice: err == nil && m.HookVoice && strings.TrimSpace(c.Hook) != "",
			Poster:    fmt.Sprintf("clips/%02d_poster.jpg", c.ID), Reason: c.Reason,
		})
	}
	if err := writeJSON(j.Path("metadata.json"), meta); err != nil {
		return err
	}
	return j.Update(func(m *job.Manifest) { m.ClipCount = len(meta.Clips) })
}
