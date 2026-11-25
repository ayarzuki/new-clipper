package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"

	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

// retimePad widens the cut so the words at a clip's edges are heard whole.
// Re-timed words come without punctuation, so lines are capped at
// lineWords words and lineSeconds seconds.
const (
	retimePad   = 1.0
	lineWords   = 10
	lineSeconds = 4.0
)

type retimeCache struct {
	Provider string            `json:"provider"`
	Start    float64           `json:"start"`
	End      float64           `json:"end"`
	Words    []transcript.Word `json:"words"`
}

// clipTranscript returns the sentences to caption one clip with. When
// d.Retime is set (the job was transcribed locally, where Whisper only times
// whole phrases), the clip's own audio is transcribed again by a provider
// with word timings, so the highlighted word matches the voice. The words
// are cached in clips/NN.words.json. If the call fails, or hears nothing,
// the job's transcript is used.
func clipTranscript(ctx context.Context, j *job.Job, d Deps, m job.Manifest, c llm.Clip, sents []transcript.Sentence) ([]transcript.Sentence, error) {
	if d.Retime == nil {
		return sents, nil
	}
	path := j.Path(fmt.Sprintf("clips/%02d.words.json", c.ID))
	var rc retimeCache
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &rc) != nil || rc.Provider != d.Retime.Name() || rc.Start != c.StartS || rc.End != c.EndS {
		words, ok, err := retimeClip(ctx, j, d, m, c)
		if err != nil || !ok {
			return sents, err
		}
		rc = retimeCache{Provider: d.Retime.Name(), Start: c.StartS, End: c.EndS, Words: words}
		if err := writeJSON(path, rc); err != nil {
			return nil, err
		}
	}
	var in []transcript.Word
	for _, w := range rc.Words {
		if mid := (w.Start + w.End) / 2; mid >= c.StartS && mid < c.EndS {
			in = append(in, w)
		}
	}
	if len(in) == 0 {
		return sents, nil
	}
	logf(d, "    clip %d: captions timed word by word by %s (%d words)", c.ID, rc.Provider, len(in))
	return transcript.GroupMax(in, lineWords, lineSeconds), nil
}

// retimeClip transcribes [start-pad, end+pad] and returns its words in
// source time. ok is false when the provider failed.
func retimeClip(ctx context.Context, j *job.Job, d Deps, m job.Manifest, c llm.Clip) ([]transcript.Word, bool, error) {
	from := max(0, c.StartS-retimePad)
	dur := c.EndS + retimePad - from
	if m.DurationS > 0 {
		dur = min(dur, m.DurationS-from)
	}
	audio := j.Path(fmt.Sprintf("clips/%02d.words.ogg", c.ID))
	defer os.Remove(audio)
	if err := d.Media.CutAudio(ctx, j.Path("audio.ogg"), audio, from, dur); err != nil {
		return nil, false, err
	}
	res, err := d.Retime.Transcribe(ctx, audio, m.Options.Lang)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		logf(d, "    clip %d: word timing from %s failed, using the transcript's timing: %v", c.ID, d.Retime.Name(), err)
		warn := fmt.Sprintf("caption word timing from %s failed for some clips; they use the local transcript's timing", d.Retime.Name())
		j.Update(func(mm *job.Manifest) {
			if !slices.Contains(mm.Warnings, warn) {
				mm.Warnings = append(mm.Warnings, warn)
			}
		})
		return nil, false, nil
	}
	j.Update(func(mm *job.Manifest) { mm.Usage.ASRAudioS += res.AudioSeconds })
	ws := res.Words
	if len(ws) == 0 {
		for _, s := range res.Segments {
			ws = append(ws, s.Words...)
		}
	}
	out := make([]transcript.Word, 0, len(ws))
	for _, w := range ws {
		w.Start, w.End = round3(w.Start+from), round3(w.End+from)
		out = append(out, w)
	}
	return out, true, nil
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
