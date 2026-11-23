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

func (d DeepSeek) Select(ctx context.Context, s []transcript.Sentence, o SelectOptions) ([]RawClip, Usage, error) {
	system, user := BuildPrompt(s, o)
	payload, _ := json.Marshal(map[string]any{
		"model": d.Model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"response_format": map[string]string{"type": "json_object"},
		"thinking":        map[string]string{"type": "disabled"},
		"temperature":     0.3,
		"max_tokens":      maxTokens(o.MaxClips),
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
			return nil, usage, err
		}
		var r chatResponse
		if err := json.Unmarshal(body, &r); err != nil {
			e := apperr.New(apperr.Provider, "DeepSeek returned invalid JSON: %s", apperr.Snippet(body))
			e.Provider = "deepseek"
			return nil, usage, e
		}
		usage.InputTokens += r.Usage.PromptTokens
		usage.OutputTokens += r.Usage.CompletionTokens
		if len(r.Choices) == 0 {
			last = string(body)
			continue
		}
		last = r.Choices[0].Message.Content
		var parsed struct {
			Clips []RawClip `json:"clips"`
		}
		if strings.TrimSpace(last) == "" || json.Unmarshal([]byte(last), &parsed) != nil || len(parsed.Clips) == 0 {
			continue
		}
		return parsed.Clips, usage, nil
	}
	e := apperr.New(apperr.Provider, "DeepSeek returned no clips: %s", apperr.Snippet([]byte(last)))
	e.Provider, e.Retryable = "deepseek", true
	return nil, usage, e
}
