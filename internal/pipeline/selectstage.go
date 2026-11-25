package pipeline

import (
	"context"
	"os"
	"path/filepath"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

func selectStage(ctx context.Context, j *job.Job, d Deps) error {
	m := j.Snapshot()
	var clips []llm.Clip
	if m.Options.Fake {
		clips = llm.FakeClips()
	} else {
		var sents []transcript.Sentence
		if err := readJSON(j.Path("transcript.json"), &sents); err != nil {
			return err
		}
		o := m.Options
		raw, usage, err := d.LLM.Select(ctx, sents, llm.SelectOptions{TargetLen: o.TargetLen, MaxClips: o.MaxClips, Lang: o.Lang})
		j.Update(func(m *job.Manifest) {
			m.Usage.LLMInputTokens += usage.InputTokens
			m.Usage.LLMOutputTokens += usage.OutputTokens
		})
		if err != nil {
			return err
		}
		clips = llm.Validate(raw, sents, m.DurationS, o.MaxClips)
		if len(clips) == 0 {
			e := apperr.New(apperr.Provider, "no usable clips: DeepSeek suggested %d, none fit 15-180 s inside the video on sentence boundaries", len(raw))
			e.Provider, e.Retryable = "deepseek", true
			return e
		}
	}
	clearClipOutputs(j)
	return writeJSON(j.Path("segments.json"), clips)
}

// clearClipOutputs removes rendered files from an earlier selection so the
// clips folder never mixes old and new clips. Hook voices stay: their cache
// is keyed by text, voice and model.
func clearClipOutputs(j *job.Job) {
	for _, pattern := range []string{"*.mp4", "*.ass", "*.srt", "*_poster.jpg", "*.track.json", "*.speech.json", "*.words.json"} {
		matches, _ := filepath.Glob(filepath.Join(j.Dir, "clips", pattern))
		for _, f := range matches {
			os.Remove(f)
		}
	}
}
