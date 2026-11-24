package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Line is one transcript line of a clip; Start is in seconds from the clip start.
type Line struct {
	Start float64
	Text  string
}

const speakerSystem = `You read the transcript of a short clip from a live stream. The streamer's microphone and the game (or whatever is on screen) share one audio track, so the transcript mixes two kinds of speech:
- STREAMER: the person on the webcam talking to viewers: reactions, jokes, commentary, questions to chat, reading donations, casual slang.
- OTHER: everyone else: game characters in cutscenes and missions, NPCs, radio, TV, songs, videos or text-to-speech playing on stream. This speech is scripted, is often in English, or reads like a stiff machine translation.
%sLines are numbered and in order. A line starting with "-" is usually a new speaker. Use the lines around each line: game characters usually talk to each other for several lines in a row, and the streamer reacts to what happens.
Return only JSON: {"other": [numbers of the OTHER lines]}. When a line could be either, it is STREAMER.`

// BuildSpeakerPrompt numbers the lines (from 1) with their clip time.
func BuildSpeakerPrompt(lines []Line, lang string) (system, user string) {
	var b strings.Builder
	b.WriteString("Lines:\n")
	for i, l := range lines {
		fmt.Fprintf(&b, "%d. [%.1fs] %s\n", i+1, l.Start, strings.TrimSpace(l.Text))
	}
	who := ""
	if lang != "" {
		who = "The streamer speaks " + langPhrase(lang) + ". "
	}
	return fmt.Sprintf(speakerSystem, who), b.String()
}

// lineNumbers reads {"other": [...]} where entries may be numbers or numeric strings.
func lineNumbers(content string) ([]int, bool) {
	var a struct {
		Other *[]any `json:"other"`
	}
	if json.Unmarshal([]byte(content), &a) != nil || a.Other == nil {
		return nil, false
	}
	var out []int
	for _, v := range *a.Other {
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case string:
			p, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
			if err != nil {
				continue
			}
			f = p
		default:
			continue
		}
		if f == math.Trunc(f) {
			out = append(out, int(f))
		}
	}
	return out, true
}

// OtherSpeakers asks which lines are not the streamer. It returns their
// 0-based indexes; ok is false when no usable answer came back.
func (d DeepSeek) OtherSpeakers(ctx context.Context, lines []Line, lang string) ([]int, bool, Usage, error) {
	if len(lines) == 0 {
		return nil, true, Usage{}, nil
	}
	system, user := BuildSpeakerPrompt(lines, lang)
	var nums []int
	_, ok, usage, err := d.chat(ctx, system, user, 0, max(500, 8*len(lines)+200), func(c string) bool {
		var good bool
		nums, good = lineNumbers(c)
		return good
	})
	if err != nil || !ok {
		return nil, false, usage, err
	}
	seen := map[int]bool{}
	var other []int
	for _, n := range nums {
		if i := n - 1; i >= 0 && i < len(lines) && !seen[i] {
			seen[i] = true
			other = append(other, i)
		}
	}
	sort.Ints(other)
	return other, true, usage, nil
}
