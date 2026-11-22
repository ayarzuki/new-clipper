// Package asr turns an audio file into timed words via a Provider
// (Fish, Groq, or the offline Fake), with chunking for long audio.
package asr

import (
	"context"
	"net/http"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/httpx"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

type Result struct {
	Words        []transcript.Word        `json:"words"`
	Segments     []transcript.Sentence    `json:"segments"`
	Turns        []transcript.SpeakerTurn `json:"turns"`
	Language     string                   `json:"language"`
	AudioSeconds float64                  `json:"audio_seconds"`
	Raw          []byte                   `json:"-"`
}

type Provider interface {
	Name() string
	MaxChunkSeconds() float64
	Transcribe(ctx context.Context, audioPath, lang string) (Result, error)
}

func client(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return httpx.NewClient()
}

func uploadRequest(url, key, model string, fields []httpx.Field, fileField, audioPath string) func() (*http.Request, error) {
	return func() (*http.Request, error) {
		body, ct, n, err := httpx.StreamMultipart(fields, fileField, "audio.ogg", "audio/ogg", audioPath)
		if err != nil {
			return nil, apperr.New(apperr.Internal, "open audio: %v", err)
		}
		req, err := http.NewRequest(http.MethodPost, url, body)
		if err != nil {
			body.Close()
			return nil, err
		}
		req.ContentLength = n
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", ct)
		if model != "" {
			req.Header.Set("model", model)
		}
		return req, nil
	}
}

func invalidJSON(provider, label string, body []byte) error {
	e := apperr.New(apperr.Provider, "%s returned invalid JSON: %s", label, apperr.Snippet(body))
	e.Provider = provider
	return e
}
