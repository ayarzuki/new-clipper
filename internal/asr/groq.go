package asr

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/ayarzuki/new-clipper/internal/httpx"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

type Groq struct {
	APIKey, BaseURL string
	HTTP            *http.Client
}

func (Groq) Name() string             { return "groq" }
func (Groq) MaxChunkSeconds() float64 { return 1200 }

type groqResponse struct {
	Duration float64 `json:"duration"`
	Language string  `json:"language"`
	Segments []struct {
		Start float64           `json:"start"`
		End   float64           `json:"end"`
		Text  string            `json:"text"`
		Words []transcript.Word `json:"words"`
	} `json:"segments"`
	Words []transcript.Word `json:"words"`
}

// Transcribe reads word timings from the top-level `words` array, which is
// where verbose_json puts them (ai-clipper read per-segment words only).
func (g Groq) Transcribe(ctx context.Context, audioPath, lang string) (Result, error) {
	fields := []httpx.Field{
		{Name: "model", Value: "whisper-large-v3-turbo"},
		{Name: "response_format", Value: "verbose_json"},
		{Name: "timestamp_granularities[]", Value: "word"},
		{Name: "timestamp_granularities[]", Value: "segment"},
	}
	if lang != "" {
		fields = append(fields, httpx.Field{Name: "language", Value: lang})
	}
	body, err := httpx.Do(ctx, client(g.HTTP), "groq",
		uploadRequest(g.BaseURL+"/openai/v1/audio/transcriptions", g.APIKey, "", fields, "file", audioPath))
	if err != nil {
		return Result{}, err
	}
	var r groqResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return Result{}, invalidJSON("groq", "Groq Whisper", body)
	}
	res := Result{Words: r.Words, AudioSeconds: r.Duration, Language: r.Language, Raw: body}
	for _, s := range r.Segments {
		res.Segments = append(res.Segments, transcript.Sentence{Start: s.Start, End: s.End, Text: s.Text, Words: s.Words})
		if len(r.Words) == 0 {
			res.Words = append(res.Words, s.Words...)
		}
	}
	return res, nil
}
