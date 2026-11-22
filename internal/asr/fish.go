package asr

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/httpx"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

// Fish calls POST /v1/asr. The model goes in the `model` header: a missing or
// wrong value silently falls back to the retiring transcribe-1.
type Fish struct {
	APIKey, Model, BaseURL string
	HTTP                   *http.Client
}

func (Fish) Name() string             { return "fish" }
func (Fish) MaxChunkSeconds() float64 { return 3300 }

var fishMarker = regexp.MustCompile(`<\|[^|]*\|>`)

type fishResponse struct {
	Duration float64 `json:"duration"`
	Segments []struct {
		Text  string  `json:"text"`
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	} `json:"segments"`
	SpeakerTurns []transcript.SpeakerTurn `json:"speaker_turns"`
	Language     string                   `json:"language"`
	LanguageCode string                   `json:"language_code"`
}

func (f Fish) Transcribe(ctx context.Context, audioPath, lang string) (Result, error) {
	fields := []httpx.Field{{Name: "ignore_timestamps", Value: "false"}, {Name: "tag_audio_events", Value: "false"}}
	if lang != "" {
		fields = append(fields, httpx.Field{Name: "language", Value: lang})
	}
	body, err := httpx.Do(ctx, client(f.HTTP), "fish",
		uploadRequest(f.BaseURL+"/v1/asr", f.APIKey, f.Model, fields, "audio", audioPath))
	if err != nil {
		return Result{}, err
	}
	var r fishResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return Result{}, invalidJSON("fish", "Fish ASR", body)
	}
	res := Result{Turns: r.SpeakerTurns, AudioSeconds: r.Duration, Raw: body, Language: r.LanguageCode}
	if res.Language == "" {
		res.Language = r.Language
	}
	for _, s := range r.Segments {
		text := strings.TrimSpace(fishMarker.ReplaceAllString(s.Text, ""))
		if text != "" {
			res.Words = append(res.Words, transcript.Word{Word: text, Start: s.Start, End: s.End})
		}
	}
	return res, nil
}
