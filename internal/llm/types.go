// Package llm asks DeepSeek for clip candidates and never trusts the answer:
// every clip is clamped, snapped to sentence boundaries and de-overlapped.
package llm

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/timecode"
)

// Stamp accepts seconds as a JSON number or any timecode.Parse string.
type Stamp float64

func (s *Stamp) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		v, ok := timecode.ParseStrict(str)
		if !ok {
			v = math.NaN()
		}
		*s = Stamp(v)
		return nil
	}
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		*s = Stamp(math.NaN())
		return nil
	}
	*s = Stamp(f)
	return nil
}

// Score accepts a number or numeric string; anything else becomes 50.
type Score int

func (s *Score) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		*s = 50
		return nil
	}
	switch x := v.(type) {
	case float64:
		*s = Score(math.Round(x))
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			*s = 50
		} else {
			*s = Score(math.Round(f))
		}
	default:
		*s = 50
	}
	return nil
}

// Tags accepts a JSON array or a string of space/comma separated tags.
type Tags []string

func (t *Tags) UnmarshalJSON(b []byte) error {
	var arr []string
	if err := json.Unmarshal(b, &arr); err == nil {
		*t = arr
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		*t = nil
		return nil
	}
	*t = strings.FieldsFunc(str, func(r rune) bool { return r == ' ' || r == ',' })
	return nil
}

type RawClip struct {
	Start         Stamp  `json:"start"`
	End           Stamp  `json:"end"`
	Title         string `json:"title"`
	Hook          string `json:"hook"`
	Caption       string `json:"caption"`
	Hashtags      Tags   `json:"hashtags"`
	ViralityScore Score  `json:"virality_score"`
	Reason        string `json:"reason"`
}

func (r *RawClip) UnmarshalJSON(b []byte) error {
	type plain RawClip
	p := plain{ViralityScore: 50}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*r = RawClip(p)
	return nil
}

// Clip is one element of segments.json (same keys as ai-clipper).
type Clip struct {
	ID            int      `json:"id"`
	Start         string   `json:"start"`
	End           string   `json:"end"`
	StartS        float64  `json:"start_s"`
	EndS          float64  `json:"end_s"`
	Duration      int      `json:"duration"`
	DurationS     float64  `json:"duration_s"`
	Title         string   `json:"title"`
	Hook          string   `json:"hook"`
	Caption       string   `json:"caption"`
	Hashtags      []string `json:"hashtags"`
	ViralityScore int      `json:"virality_score"`
	Score         int      `json:"score"`
	Reason        string   `json:"reason"`
}

type SelectOptions struct {
	TargetLen, MaxClips int
	Lang                string
}

type Usage struct{ InputTokens, OutputTokens int }
