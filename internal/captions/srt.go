package captions

import (
	"fmt"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/timecode"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

// BuildSRT ports server.py generate_srt: sentence-level, clip-relative cues.
func BuildSRT(sentences []transcript.Sentence, clipStart, clipEnd float64) string {
	var lines []string
	idx := 0
	for _, s := range sentences {
		if !(s.End > clipStart && s.Start < clipEnd) {
			continue
		}
		idx++
		rs := max(0.0, s.Start-clipStart)
		re := min(clipEnd-clipStart, s.End-clipStart)
		if re <= rs {
			re = rs + 1.0
		}
		lines = append(lines, fmt.Sprintf("%d\n%s --> %s\n%s\n", idx, timecode.SRT(rs), timecode.SRT(re), strings.TrimSpace(s.Text)))
	}
	if len(lines) == 0 {
		return fmt.Sprintf("1\n00:00:00,000 --> %s\n[No dialogue]\n", timecode.SRT(clipEnd-clipStart))
	}
	return strings.TrimSpace(strings.Join(lines, "\n")) + "\n"
}
