package llm

import (
	"fmt"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/timecode"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

// basePrompt is ai-clipper's prompt contract; the clip count and the
// spread across the video are appended by BuildPrompt.
const basePrompt = "You are a short-form video editor. Given a timestamped transcript, select the best " +
	"self-contained moments for vertical shorts. Return strict JSON: " +
	"{\"clips\":[{\"start\":\"HH:MM:SS.mmm\",\"end\":\"HH:MM:SS.mmm\",\"title\":str,\"hook\":str (≤7 words, shown first 3s),\"caption\":str (post caption),\"hashtags\":[str],\"virality_score\":int 0-100,\"reason\":str}]}. " +
	"Rules: duration 20–59 s (hard max 180 s); cut on sentence boundaries only, add 0.2 s padding; " +
	"each clip must work without context (setup → payoff); no overlaps; "

const jsonExample = `{"clips":[{"start":"00:01:02.500","end":"00:01:47.000","title":"...","hook":"...","caption":"...","hashtags":["#tag"],"virality_score":87,"reason":"..."}]}`

var langNames = map[string]string{"id": "Indonesian", "en": "English", "ms": "Malay", "ja": "Japanese", "zh": "Chinese"}

func langPhrase(code string) string {
	if code == "" {
		return "the same language as the transcript"
	}
	if n, ok := langNames[strings.ToLower(code)]; ok {
		return n
	}
	return code
}

func BuildPrompt(s []transcript.Sentence, o SelectOptions) (system, user string) {
	target := o.TargetLen
	if target <= 0 {
		target = 45
	}
	count := o.MaxClips
	if count <= 0 {
		count = 10
	}
	system = fmt.Sprintf("%sreturn %d clips (fewer only if the video truly has fewer good moments), ordered by virality_score. "+
		"Spread the clips across the whole video, from the beginning to the end, not only the first part. "+
		"Target clip length about %ds. Write title, hook, caption and hashtags in %s. Return json only, like: %s",
		basePrompt, count, target, langPhrase(o.Lang), jsonExample)
	var lines []string
	for _, x := range s {
		text := strings.TrimSpace(x.Text)
		if text == "" {
			continue
		}
		if x.Speaker != "" {
			lines = append(lines, fmt.Sprintf("[%s] (%s) %s", timecode.Clock(x.Start), x.Speaker, text))
		} else {
			lines = append(lines, fmt.Sprintf("[%s] %s", timecode.Clock(x.Start), text))
		}
	}
	return system, strings.Join(lines, "\n")
}
