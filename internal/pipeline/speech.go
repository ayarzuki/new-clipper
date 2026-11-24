package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/timecode"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

// SpeechLabeler tells the streamer's lines apart from game or video speech
// that shares the same audio track.
type SpeechLabeler interface {
	OtherSpeakers(ctx context.Context, lines []llm.Line, lang string) ([]int, bool, llm.Usage, error)
}

// streamerOnly reports whether captions should keep only the streamer.
// auto does so for streams (split layout: a facecam was found or given).
func streamerOnly(m job.Manifest) bool {
	switch m.Options.Captions {
	case "streamer":
		return true
	case "all":
		return false
	default:
		return m.Layout == "split"
	}
}

func sentenceOfWords(ws []transcript.Word) transcript.Sentence {
	parts := make([]string, 0, len(ws))
	for _, w := range ws {
		if t := strings.TrimSpace(w.Word); t != "" {
			parts = append(parts, t)
		}
	}
	return transcript.Sentence{Start: timecode.Round2(ws[0].Start), End: timecode.Round2(ws[len(ws)-1].End),
		Text: strings.Join(parts, " "), Speaker: ws[0].Speaker, Words: ws}
}

// speakerDash marks a word where Whisper starts a new speaker ("-I'm").
func speakerDash(w string) bool {
	w = strings.TrimSpace(w)
	return len(w) > 1 && w[0] == '-' && w[1] != '-'
}

// clipLines returns the sentences with a word inside [start, end), split
// where Whisper marks a new speaker, so each line has one speaker.
func clipLines(sents []transcript.Sentence, start, end float64) []transcript.Sentence {
	var out []transcript.Sentence
	for _, s := range sents {
		in := false
		for _, w := range s.Words {
			in = in || (w.End > start && w.Start < end)
		}
		if !in {
			continue
		}
		cut := 0
		for i, w := range s.Words {
			if i > cut && speakerDash(w.Word) {
				out = append(out, sentenceOfWords(s.Words[cut:i]))
				cut = i
			}
		}
		out = append(out, sentenceOfWords(s.Words[cut:]))
	}
	return out
}

type speechCache struct {
	Start float64  `json:"start"`
	End   float64  `json:"end"`
	Lines []string `json:"lines"`
	Other []int    `json:"other"`
}

// captionSentences returns the sentences to caption for one clip. For a
// stream it drops lines that are not the streamer (game characters, videos),
// asking the LLM once per clip and caching the answer in clips/NN.speech.json.
// When the answer is unusable every line is kept and nothing is cached.
func captionSentences(ctx context.Context, j *job.Job, d Deps, m job.Manifest, c llm.Clip, sents []transcript.Sentence) ([]transcript.Sentence, error) {
	if d.Speech == nil || !streamerOnly(m) {
		return sents, nil
	}
	lines := clipLines(sents, c.StartS, c.EndS)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.Text
	}
	path := j.Path(fmt.Sprintf("clips/%02d.speech.json", c.ID))
	var sc speechCache
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &sc) != nil || sc.Start != c.StartS || sc.End != c.EndS || !slices.Equal(sc.Lines, texts) {
		in := make([]llm.Line, len(lines))
		for i, l := range lines {
			in[i] = llm.Line{Start: max(0, l.Start-c.StartS), Text: l.Text}
		}
		other, ok, usage, err := d.Speech.OtherSpeakers(ctx, in, m.Options.Lang)
		j.Update(func(mm *job.Manifest) {
			mm.Usage.LLMInputTokens += usage.InputTokens
			mm.Usage.LLMOutputTokens += usage.OutputTokens
		})
		if err != nil {
			return nil, err
		}
		if !ok {
			logf(d, "    clip %d: could not tell the streamer's lines apart, captioning everything", c.ID)
			return sents, nil
		}
		sc = speechCache{Start: c.StartS, End: c.EndS, Lines: texts, Other: other}
		if err := writeJSON(path, sc); err != nil {
			return nil, err
		}
	}
	var kept []transcript.Sentence
	for i, l := range lines {
		if !slices.Contains(sc.Other, i) {
			kept = append(kept, l)
		}
	}
	logf(d, "    clip %d: captions keep %d of %d lines (streamer only)", c.ID, len(kept), len(lines))
	return kept, nil
}
