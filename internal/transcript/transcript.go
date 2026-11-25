// Package transcript holds the word/sentence model written to transcript.json
// and the rules that turn a provider's word stream into sentences.
package transcript

import (
	"strings"

	"github.com/ayarzuki/new-clipper/internal/timecode"
)

type Word struct {
	Word    string  `json:"word"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Speaker string  `json:"speaker,omitempty"`
}

type Sentence struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
	Speaker string  `json:"speaker,omitempty"`
	Words   []Word  `json:"words"`
}

type SpeakerTurn struct {
	Speaker string  `json:"speaker"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
}

const (
	maxGap     = 0.7
	maxWords   = 20
	maxSeconds = 8.0
	eps        = 1e-9
)

func endsSentence(word string) bool {
	t := strings.TrimRight(strings.TrimSpace(word), "\"'”’)")
	return strings.HasSuffix(t, ".") || strings.HasSuffix(t, "?") ||
		strings.HasSuffix(t, "!") || strings.HasSuffix(t, "…")
}

func joinWords(ws []Word) string {
	parts := make([]string, 0, len(ws))
	for _, w := range ws {
		if t := strings.TrimSpace(w.Word); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

func sentenceOf(ws []Word) Sentence {
	return Sentence{
		Start: timecode.Round2(ws[0].Start),
		End:   timecode.Round2(ws[len(ws)-1].End),
		Text:  joinWords(ws),
		Words: ws,
	}
}

// Group splits a flat word stream at sentence punctuation, pauses >= 0.7 s,
// 20 words, or 8 s of span — whichever comes first.
func Group(words []Word) []Sentence { return GroupMax(words, maxWords, maxSeconds) }

// GroupMax is Group with other word and span limits, for caption-sized lines
// from providers that send words without punctuation.
func GroupMax(words []Word, maxWords int, maxSeconds float64) []Sentence {
	out := []Sentence{}
	var cur []Word
	for i, w := range words {
		cur = append(cur, w)
		gapBreak := i+1 < len(words) && words[i+1].Start-w.End >= maxGap-eps
		if endsSentence(w.Word) || gapBreak || len(cur) >= maxWords || w.End-cur[0].Start >= maxSeconds-eps {
			out = append(out, sentenceOf(cur))
			cur = nil
		}
	}
	if len(cur) > 0 {
		out = append(out, sentenceOf(cur))
	}
	return out
}

func hintFor(hints []Sentence, w Word) int {
	mid := (w.Start + w.End) / 2
	for i, h := range hints {
		if h.Start <= mid && mid <= h.End {
			return i
		}
	}
	idx := 0
	for i, h := range hints {
		if h.Start <= w.Start {
			idx = i
		}
	}
	return idx
}

func speakerLabel(s string) string {
	if n, ok := strings.CutPrefix(s, "speaker:"); ok {
		return "S" + n
	}
	return s
}

func AssignSpeakers(words []Word, turns []SpeakerTurn) []Word {
	if len(turns) == 0 {
		return words
	}
	out := make([]Word, len(words))
	for i, w := range words {
		best, bestOverlap := "", 0.0
		for _, t := range turns {
			ov := min(w.End, t.End) - max(w.Start, t.Start)
			if ov > bestOverlap {
				best, bestOverlap = speakerLabel(t.Speaker), ov
			}
		}
		w.Speaker = best
		out[i] = w
	}
	return out
}

func majoritySpeaker(ws []Word) string {
	counts := map[string]int{}
	order := []string{}
	for _, w := range ws {
		if w.Speaker == "" {
			continue
		}
		if counts[w.Speaker] == 0 {
			order = append(order, w.Speaker)
		}
		counts[w.Speaker]++
	}
	best := ""
	for _, s := range order {
		if counts[s] > counts[best] {
			best = s
		}
	}
	return best
}

// Build produces transcript.json sentences. Provider segments (hints) win
// when present, as in ai-clipper; otherwise words are grouped by Group.
func Build(words []Word, hints []Sentence, turns []SpeakerTurn) []Sentence {
	words = AssignSpeakers(words, turns)
	var out []Sentence
	if len(hints) == 0 {
		out = Group(words)
	} else {
		out = make([]Sentence, len(hints))
		for i, h := range hints {
			out[i] = Sentence{Start: timecode.Round2(h.Start), End: timecode.Round2(h.End), Text: strings.TrimSpace(h.Text)}
			if len(words) == 0 {
				out[i].Words = AssignSpeakers(h.Words, turns)
			}
		}
		for _, w := range words {
			i := hintFor(hints, w)
			out[i].Words = append(out[i].Words, w)
		}
		for i := range out {
			if out[i].Words == nil {
				out[i].Words = []Word{}
			}
			if out[i].Text == "" {
				out[i].Text = joinWords(out[i].Words)
			}
		}
	}
	for i := range out {
		out[i].Speaker = majoritySpeaker(out[i].Words)
	}
	if out == nil {
		out = []Sentence{}
	}
	return out
}
