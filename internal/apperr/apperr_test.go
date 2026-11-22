package apperr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestExitCodes(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, 0},
		{New(Internal, "x"), 1},
		{New(BadInput, "x"), 2},
		{New(Config, "x"), 3},
		{New(Provider, "x"), 4},
		{New(Media, "x"), 5},
		{New(Busy, "x"), 6},
		{New(StillRunning, "x"), 7},
		{New(NoSpeech, "x"), 8},
		{errors.New("x"), 1},
		{fmt.Errorf("wrapped: %w", New(Config, "k")), 3},
	}
	for _, c := range cases {
		if got := ExitCode(c.err); got != c.want {
			t.Errorf("ExitCode(%v) = %d, want %d", c.err, got, c.want)
		}
	}
}

func TestHTTPErrorSnippetAndRetryable(t *testing.T) {
	e := HTTP("fish", 401, bytes.Repeat([]byte("a"), 1000))
	if e.Code != Provider || e.HTTPStatus != 401 || e.Retryable || e.Provider != "fish" {
		t.Fatalf("unexpected: %+v", e)
	}
	if len(e.Message) > len("fish HTTP 401: ")+300 {
		t.Fatalf("message too long: %d", len(e.Message))
	}
	if !HTTP("groq", 429, nil).Retryable || !HTTP("groq", 503, nil).Retryable {
		t.Fatal("429 and 5xx must be retryable")
	}
}

func TestAsWrapsPlainErrors(t *testing.T) {
	e := As(errors.New("boom"))
	if e.Code != Internal || e.Message != "boom" {
		t.Fatalf("got %+v", e)
	}
}

func TestJobIDSerialized(t *testing.T) {
	e := New(Busy, "busy")
	e.JobID = "a"
	b, _ := json.Marshal(e)
	if !strings.Contains(string(b), `"job_id":"a"`) {
		t.Fatalf("%s", b)
	}
}
