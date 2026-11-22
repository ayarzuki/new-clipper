package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/httpx"
)

func init() { httpx.Backoff = time.Millisecond }

var audio = bytes.Repeat([]byte("ID3-mp3-bytes"), 5000)

func fishServer(t *testing.T, status int, got *map[string]any, model *string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tts" || r.Header.Get("Authorization") != "Bearer fk" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("path %s headers %v", r.URL.Path, r.Header)
		}
		*model = r.Header.Get("model")
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, got)
		if status != 200 {
			w.WriteHeader(status)
			w.Write([]byte(`{"status":` + http.StatusText(status) + `}`))
			return
		}
		fl := w.(http.Flusher)
		for i := 0; i < len(audio); i += 4096 {
			w.Write(audio[i:min(i+4096, len(audio))])
			fl.Flush()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFishTTSRequest(t *testing.T) {
	var body map[string]any
	var model string
	srv := fishServer(t, 200, &body, &model)
	dst := filepath.Join(t.TempDir(), "01_hook.mp3")
	n, err := Fish{APIKey: "fk", Model: "s2.1-pro", BaseURL: srv.URL, VoiceID: "v1"}.Synthesize(context.Background(), "Stop doing this", dst)
	if err != nil || n != 15 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if model != "s2.1-pro" || body["text"] != "Stop doing this" || body["reference_id"] != "v1" || body["format"] != "mp3" ||
		body["mp3_bitrate"] != float64(128) || body["normalize"] != true {
		t.Fatalf("model=%q body=%v", model, body)
	}
	if b, _ := os.ReadFile(dst); !bytes.Equal(b, audio) {
		t.Fatal("audio bytes differ")
	}
	if _, err := os.Stat(dst + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("tmp file left behind")
	}
}

func TestFishTTSNoVoiceOmitsField(t *testing.T) {
	var body map[string]any
	var model string
	srv := fishServer(t, 200, &body, &model)
	Fish{APIKey: "fk", Model: "s2.1-pro", BaseURL: srv.URL}.Synthesize(context.Background(), "Hi", filepath.Join(t.TempDir(), "h.mp3"))
	if _, ok := body["reference_id"]; ok {
		t.Fatalf("reference_id must be omitted: %v", body)
	}
}

func TestFishTTSError(t *testing.T) {
	for status, hint := range map[int]string{402: "credit", 400: "FISH_VOICE_ID", 404: "FISH_VOICE_ID", 422: "FISH_VOICE_ID"} {
		var body map[string]any
		var model string
		srv := fishServer(t, status, &body, &model)
		dst := filepath.Join(t.TempDir(), "h.mp3")
		_, err := Fish{APIKey: "fk", Model: "m", BaseURL: srv.URL}.Synthesize(context.Background(), "Hi", dst)
		e := apperr.As(err)
		if e.Code != apperr.Provider || e.Provider != "fish" || e.HTTPStatus != status || !strings.Contains(e.Hint, hint) {
			t.Fatalf("status %d: %+v", status, e)
		}
		if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("status %d: dst must not exist", status)
		}
	}
}
