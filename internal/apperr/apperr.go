// Package apperr is the error model shared by every command: a typed code
// that maps to a process exit code and serializes into the CLI's error JSON.
package apperr

import (
	"errors"
	"fmt"
)

type Code string

const (
	Internal     Code = "internal"
	BadInput     Code = "bad_input"
	Config       Code = "config"
	Provider     Code = "provider_error"
	Media        Code = "media_error"
	Busy         Code = "busy"
	StillRunning Code = "still_running"
	NoSpeech     Code = "no_speech"
)

var exitCodes = map[Code]int{
	Internal: 1, BadInput: 2, Config: 3, Provider: 4,
	Media: 5, Busy: 6, StillRunning: 7, NoSpeech: 8,
}

type Error struct {
	Code       Code   `json:"code"`
	Provider   string `json:"provider,omitempty"`
	Stage      string `json:"stage,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Message    string `json:"message"`
	Retryable  bool   `json:"retryable"`
	Hint       string `json:"hint,omitempty"`
	JobID      string `json:"job_id,omitempty"`
	Err        error  `json:"-"`
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Err }

func New(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

const snippetLen = 300

func Snippet(b []byte) string {
	s := string(b)
	if len(s) > snippetLen {
		s = s[:snippetLen]
	}
	return s
}

func HTTP(provider string, status int, body []byte) *Error {
	return &Error{
		Code:       Provider,
		Provider:   provider,
		HTTPStatus: status,
		Message:    fmt.Sprintf("%s HTTP %d: %s", provider, status, Snippet(body)),
		Retryable:  status == 429 || status >= 500,
	}
}

func As(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Code: Internal, Message: err.Error(), Err: err}
}

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	if c, ok := exitCodes[As(err).Code]; ok {
		return c
	}
	return 1
}
