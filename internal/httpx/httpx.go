// Package httpx is the provider HTTP plumbing: bounded retries with backoff
// and streaming multipart bodies with a known Content-Length.
package httpx

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

var Backoff = time.Second

const (
	attempts = 4
	maxBody  = 64 << 20
)

func NewClient() *http.Client { return &http.Client{Timeout: 10 * time.Minute} }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Do sends the request built by build (called once per attempt, so bodies
// are fresh) and returns the body of the first 2xx response.
func Do(ctx context.Context, c *http.Client, provider string, build func() (*http.Request, error)) ([]byte, error) {
	var last *apperr.Error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			d := Backoff << (i - 1)
			d += time.Duration(rand.Int64N(int64(d)/2 + 1))
			if err := sleep(ctx, d); err != nil {
				return nil, &apperr.Error{Code: apperr.Provider, Provider: provider, Message: provider + " request cancelled: " + err.Error()}
			}
		}
		req, err := build()
		if err != nil {
			return nil, apperr.As(err)
		}
		resp, err := c.Do(req.WithContext(ctx))
		if err != nil {
			last = &apperr.Error{Code: apperr.Provider, Provider: provider, Retryable: true,
				Message: fmt.Sprintf("%s network error: %s", provider, apperr.Snippet([]byte(err.Error())))}
			if ctx.Err() != nil {
				return nil, last
			}
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
		if resp.StatusCode/100 == 2 {
			if rerr != nil {
				last = &apperr.Error{Code: apperr.Provider, Provider: provider, Retryable: true,
					Message: fmt.Sprintf("%s read error: %v", provider, rerr)}
				continue
			}
			return body, nil
		}
		last = apperr.HTTP(provider, resp.StatusCode, body)
		if !last.Retryable {
			return nil, last
		}
	}
	return nil, last
}
