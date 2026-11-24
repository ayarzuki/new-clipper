package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/httpx"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

type DeepSeek struct {
	APIKey, Model, BaseURL string
	HTTP                   *http.Client
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// maxTokens leaves room for every requested clip (~350 tokens each).
func maxTokens(clips int) int {
	if clips <= 0 {
		clips = 10
	}
	return max(4000, 350*clips+500)
}

// contentAttempts covers DeepSeek's documented blank-content responses in JSON mode.
const contentAttempts = 3

// chat sends one JSON-mode request and retries when the content is blank or
// accept rejects it (DeepSeek documents blank content in JSON mode). It
// returns the last content and whether accept took it.
func (d DeepSeek) chat(ctx context.Context, system, user string, temperature float64, maxTok int, accept func(string) bool) (string, bool, Usage, error) {
	payload, _ := json.Marshal(map[string]any{
		"model": d.Model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"response_format": map[string]string{"type": "json_object"},
		"thinking":        map[string]string{"type": "disabled"},
		"temperature":     temperature,
		"max_tokens":      maxTok,
	})
	c := d.HTTP
	if c == nil {
		c = httpx.NewClient()
	}
	var usage Usage
	last := ""
	for i := 0; i < contentAttempts; i++ {
		body, err := httpx.Do(ctx, c, "deepseek", func() (*http.Request, error) {
			req, err := http.NewRequest(http.MethodPost, d.BaseURL+"/chat/completions", bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+d.APIKey)
			req.Header.Set("Content-Type", "application/json")
			return req, nil
		})
		if err != nil {
			return "", false, usage, err
		}
		var r chatResponse
		if err := json.Unmarshal(body, &r); err != nil {
			e := apperr.New(apperr.Provider, "DeepSeek returned invalid JSON: %s", apperr.Snippet(body))
			e.Provider = "deepseek"
			return "", false, usage, e
		}
		usage.InputTokens += r.Usage.PromptTokens
		usage.OutputTokens += r.Usage.CompletionTokens
		if len(r.Choices) == 0 {
			last = string(body)
			continue
		}
		last = r.Choices[0].Message.Content
		if strings.TrimSpace(last) != "" && accept(last) {
			return last, true, usage, nil
		}
	}
	return last, false, usage, nil
}

type clipsAnswer struct {
	Clips []RawClip `json:"clips"`
}

func (d DeepSeek) Select(ctx context.Context, s []transcript.Sentence, o SelectOptions) ([]RawClip, Usage, error) {
	system, user := BuildPrompt(s, o)
	var parsed clipsAnswer
	last, ok, usage, err := d.chat(ctx, system, user, 0.3, maxTokens(o.MaxClips), func(c string) bool {
		parsed = clipsAnswer{}
		return json.Unmarshal([]byte(c), &parsed) == nil && len(parsed.Clips) > 0
	})
	if err != nil {
		return nil, usage, err
	}
	if !ok {
		e := apperr.New(apperr.Provider, "DeepSeek returned no clips: %s", apperr.Snippet([]byte(last)))
		e.Provider, e.Retryable = "deepseek", true
		return nil, usage, e
	}
	return parsed.Clips, usage, nil
}
