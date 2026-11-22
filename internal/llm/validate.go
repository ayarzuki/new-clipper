package llm

import (
	"fmt"
	"math"
	"sort"

	"github.com/ayarzuki/new-clipper/internal/timecode"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

const (
	pad        = 0.2
	minClip    = 15.0
	maxClip    = 180.0
	maxOverlap = 0.30
)

func nearest(target float64, s []transcript.Sentence, pick func(transcript.Sentence) float64) float64 {
	best, bestD := target, math.Inf(1)
	for _, x := range s {
		if d := math.Abs(pick(x) - target); d < bestD {
			best, bestD = pick(x), d
		}
	}
	return best
}

type candidate struct {
	start, end float64
	raw        RawClip
}

// Validate turns LLM suggestions into clips that are inside the video, start
// and end on sentence boundaries, fit 15–180 s and overlap at most 30 %.
func Validate(raw []RawClip, s []transcript.Sentence, durationS float64, maxClips int) []Clip {
	clamp := func(v float64) float64 {
		v = max(0, v)
		if durationS > 0 {
			v = min(durationS, v)
		}
		return v
	}
	var cands []candidate
	finite := func(v Stamp) bool { return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) }
	for _, r := range raw {
		if !finite(r.Start) || !finite(r.End) {
			continue
		}
		st, en := clamp(float64(r.Start)), clamp(float64(r.End))
		if len(s) > 0 {
			st = nearest(st, s, func(x transcript.Sentence) float64 { return x.Start })
			en = nearest(en, s, func(x transcript.Sentence) float64 { return x.End })
		}
		if en <= st {
			continue
		}
		st, en = clamp(st-pad), clamp(en+pad)
		if d := en - st; d < minClip || d > maxClip {
			continue
		}
		cands = append(cands, candidate{st, en, r})
	}
	sort.SliceStable(cands, func(a, b int) bool { return cands[a].raw.ViralityScore > cands[b].raw.ViralityScore })

	var kept []candidate
	for _, c := range cands {
		ok := true
		for _, k := range kept {
			ov := min(c.end, k.end) - max(c.start, k.start)
			if ov > 0 && ov/min(c.end-c.start, k.end-k.start) > maxOverlap {
				ok = false
				break
			}
		}
		if ok {
			kept = append(kept, c)
		}
		if maxClips > 0 && len(kept) == maxClips {
			break
		}
	}

	out := make([]Clip, len(kept))
	for i, c := range kept {
		title := c.raw.Title
		if title == "" {
			title = fmt.Sprintf("Clip %d", i+1)
		}
		tags := []string(c.raw.Hashtags)
		if tags == nil {
			tags = []string{}
		}
		d := c.end - c.start
		out[i] = Clip{
			ID: i + 1, Start: timecode.Clock(c.start), End: timecode.Clock(c.end),
			StartS: timecode.Round2(c.start), EndS: timecode.Round2(c.end),
			Duration: int(math.RoundToEven(d)), DurationS: timecode.Round2(d),
			Title: title, Hook: c.raw.Hook, Caption: c.raw.Caption, Hashtags: tags,
			ViralityScore: int(c.raw.ViralityScore), Score: int(c.raw.ViralityScore), Reason: c.raw.Reason,
		}
	}
	return out
}
