// Package tts voices a clip's hook with Fish Audio text-to-speech.
package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/httpx"
)

type Fish struct {
	APIKey, Model, BaseURL, VoiceID string
	HTTP                            *http.Client
}

type request struct {
	Text        string `json:"text"`
	ReferenceID string `json:"reference_id,omitempty"`
	Format      string `json:"format"`
	MP3Bitrate  int    `json:"mp3_bitrate"`
	Normalize   bool   `json:"normalize"`
}

func hintFor(status int) string {
	switch status {
	case 401, 403:
		return "check FISH_API_KEY"
	case 402:
		return "add credit to the Fish Audio account (paid TTS models return 402 without credit)"
	case 400, 404, 422:
		return "check FISH_VOICE_ID (a voice model id from fish.audio) or run with --hook-voice off"
	}
	return ""
}

// Synthesize writes the spoken hook to dst and returns the UTF-8 bytes billed.
func (f Fish) Synthesize(ctx context.Context, text, dst string) (int, error) {
	payload, _ := json.Marshal(request{Text: text, ReferenceID: f.VoiceID, Format: "mp3", MP3Bitrate: 128, Normalize: true})
	c := f.HTTP
	if c == nil {
		c = httpx.NewClient()
	}
	body, err := httpx.Do(ctx, c, "fish", func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, f.BaseURL+"/v1/tts", bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+f.APIKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("model", f.Model)
		return req, nil
	})
	if err != nil {
		e := apperr.As(err)
		if e.Hint == "" {
			e.Hint = hintFor(e.HTTPStatus)
		}
		return 0, e
	}
	if len(body) == 0 {
		e := apperr.New(apperr.Provider, "Fish TTS returned no audio")
		e.Provider, e.Retryable = "fish", true
		return 0, e
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return 0, apperr.New(apperr.Internal, "write hook audio: %v", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return 0, apperr.New(apperr.Internal, "write hook audio: %v", err)
	}
	return len(text), nil
}
