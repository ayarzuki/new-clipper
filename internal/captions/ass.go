package captions

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/timecode"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

type ASSInput struct {
	Hook               string
	ClipStart, ClipEnd float64
	Sentences          []transcript.Sentence
	Template           Template
	HookWindow         float64
	FontMap            func(string) string
	// DropEmoji removes the emoji prefix; the bundled fonts have no emoji
	// glyph, so libass would burn an empty box.
	DropEmoji bool
	// MarginV overrides the template's caption margin when > 0 (the split
	// layout puts captions on the seam between gameplay and facecam).
	MarginV int
}

var sentenceEnd = regexp.MustCompile(`[.?!]["']?$`)

var sanitizer = strings.NewReplacer("{", "(", "}", ")", `\`, "/", "\r\n", " ", "\r", " ", "\n", " ")

// sanitize keeps LLM/ASR text literal: ASS has no escape for override braces.
func sanitize(s string) string { return sanitizer.Replace(s) }

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func flag(b bool) int {
	if b {
		return -1
	}
	return 0
}

type relWord struct {
	word       string
	start, end float64
}

const assHeader = `[Script Info]
ScriptType: v4.00+
PlayResX: 1080
PlayResY: 1920
ScaledBorderAndShadow: yes

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,%s,%s,%s,%s,%s,%s,%d,%d,0,0,100,100,0,0,1,%s,%s,%d,40,40,%d,1
Style: Hook,%s,84,&H00FFFFFF,&H00FFFFFF,&H00000000,&H80000000,-1,0,0,0,100,100,0,0,1,5,2,8,60,60,200,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`

// BuildASS is a line-by-line port of ai-clipper's _build_ass.
func BuildASS(in ASSInput) string {
	fm := in.FontMap
	if fm == nil {
		fm = func(s string) string { return s }
	}
	a := in.Template.ASS
	clipDur := in.ClipEnd - in.ClipStart

	var words []relWord
	for _, s := range in.Sentences {
		for _, w := range s.Words {
			if w.End > in.ClipStart && w.Start < in.ClipEnd {
				words = append(words, relWord{
					word:  sanitize(w.Word),
					start: max(0.0, w.Start-in.ClipStart),
					end:   min(clipDur, w.End-in.ClipStart),
				})
			}
		}
	}

	marginV := a.MarginV
	if in.MarginV > 0 {
		marginV = in.MarginV
	}
	var b strings.Builder
	fmt.Fprintf(&b, assHeader, fm(a.Fontname), num(a.Fontsize), a.PrimaryColour, a.SecondaryColour,
		a.OutlineColour, a.BackColour, flag(a.Bold), flag(a.Italic), num(a.Outline), num(a.Shadow),
		a.Alignment, marginV, fm("Arial"))

	up := func(s string) string {
		if a.Uppercase {
			return strings.ToUpper(s)
		}
		return s
	}

	var events []string
	if hook := up(sanitize(strings.TrimSpace(in.Hook))); hook != "" {
		events = append(events, fmt.Sprintf("Dialogue: 1,0:00:00.00,%s,Hook,,0,0,0,,{\\fade(200,300)}%s", timecode.ASS(in.HookWindow), hook))
	}

	var cues [][]relWord
	var cur []relWord
	for _, w := range words {
		cur = append(cur, w)
		if sentenceEnd.MatchString(strings.TrimSpace(w.word)) || len(cur) >= a.WordsPerCue {
			cues = append(cues, cur)
			cur = nil
		}
	}
	if len(cur) > 0 {
		cues = append(cues, cur)
	}

	for idx, chunk := range cues {
		start, end := chunk[0].start, chunk[len(chunk)-1].end
		if end <= start {
			end = start + 1.0
		}
		var text string
		switch a.Effect {
		case "karaoke", "pop", "bounce", "glow":
			parts := make([]string, len(chunk))
			for i, w := range chunk {
				parts[i] = fmt.Sprintf("{\\k%d}%s", max(10, int((w.end-w.start)*100)), up(w.word))
			}
			text = strings.Join(parts, " ")
			if a.Emoji && !in.DropEmoji && idx == 0 {
				text = "🔥 " + text
			}
		case "clean":
			text = "{\\fad(150,150)}" + joinWith(chunk, up)
		case "typewriter":
			text = up(chunk[0].word) + "|"
		case "ticker":
			text = "{\\an2\\bord2}" + joinWith(chunk, strings.ToUpper)
		default:
			text = joinWith(chunk, func(s string) string { return s })
		}
		events = append(events, fmt.Sprintf("Dialogue: 0,%s,%s,Default,,0,0,0,,%s", timecode.ASS(start), timecode.ASS(end), text))
	}
	b.WriteString(strings.Join(events, "\n"))
	b.WriteString("\n")
	return b.String()
}

func joinWith(ws []relWord, f func(string) string) string {
	parts := make([]string, len(ws))
	for i, w := range ws {
		parts[i] = f(w.word)
	}
	return strings.Join(parts, " ")
}
