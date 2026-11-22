package httpx

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

func init() { Backoff = time.Millisecond }

func statusSeq(codes ...int) (*httptest.Server, *int32) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := atomic.AddInt32(&n, 1) - 1
		code := codes[min(int(i), len(codes)-1)]
		w.WriteHeader(code)
		w.Write([]byte("body-" + http.StatusText(code)))
	}))
	return srv, &n
}

func get(url string, builds *int) func() (*http.Request, error) {
	return func() (*http.Request, error) {
		*builds++
		return http.NewRequest("GET", url, nil)
	}
}

func TestDoRetriesThenSucceeds(t *testing.T) {
	srv, n := statusSeq(429, 503, 200)
	defer srv.Close()
	builds := 0
	body, err := Do(context.Background(), NewClient(), "fish", get(srv.URL, &builds))
	if err != nil || string(body) != "body-OK" || *n != 3 || builds != 3 {
		t.Fatalf("body=%q err=%v requests=%d builds=%d", body, err, *n, builds)
	}
}

func TestDoNoRetryOn401(t *testing.T) {
	srv, n := statusSeq(401)
	defer srv.Close()
	builds := 0
	_, err := Do(context.Background(), NewClient(), "fish", get(srv.URL, &builds))
	e := apperr.As(err)
	if *n != 1 || e.Code != apperr.Provider || e.HTTPStatus != 401 || e.Retryable || e.Provider != "fish" {
		t.Fatalf("requests=%d err=%+v", *n, e)
	}
}

func TestDoExhausted(t *testing.T) {
	srv, n := statusSeq(500)
	defer srv.Close()
	builds := 0
	_, err := Do(context.Background(), NewClient(), "groq", get(srv.URL, &builds))
	if e := apperr.As(err); *n != 4 || !e.Retryable || e.HTTPStatus != 500 {
		t.Fatalf("requests=%d err=%+v", *n, e)
	}
}

func TestDoNetworkErrorIsRetryableProvider(t *testing.T) {
	builds := 0
	_, err := Do(context.Background(), NewClient(), "deepseek", get("http://127.0.0.1:1", &builds))
	if e := apperr.As(err); e.Code != apperr.Provider || !e.Retryable || builds != 4 {
		t.Fatalf("builds=%d err=%+v", builds, e)
	}
}

func TestStreamMultipartFieldsAndFile(t *testing.T) {
	data := make([]byte, 1<<20)
	rand.Read(data)
	path := filepath.Join(t.TempDir(), "a.ogg")
	os.WriteFile(path, data, 0o644)
	var got []byte
	var fields map[string][]string
	var clen int64
	var chunked bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clen, chunked = r.ContentLength, len(r.TransferEncoding) > 0
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Error(err)
			return
		}
		fields = r.MultipartForm.Value
		f, h, _ := r.FormFile("audio")
		got, _ = io.ReadAll(f)
		if h.Filename != "audio.ogg" || h.Header.Get("Content-Type") != "audio/ogg" {
			t.Errorf("file header: %v", h.Header)
		}
	}))
	defer srv.Close()
	body, ct, n, err := StreamMultipart([]Field{{"a", "1"}, {"g[]", "x"}, {"g[]", "y"}}, "audio", "audio.ogg", "audio/ogg", path)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", srv.URL, body)
	req.ContentLength = n
	req.Header.Set("Content-Type", ct)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !bytes.Equal(got, data) || fields["a"][0] != "1" || len(fields["g[]"]) != 2 {
		t.Fatalf("file equal=%v fields=%v", bytes.Equal(got, data), fields)
	}
	if clen != n || chunked {
		t.Fatalf("want fixed Content-Length %d, got %d chunked=%v", n, clen, chunked)
	}
}

func TestStreamMultipartMissingFile(t *testing.T) {
	if _, _, _, err := StreamMultipart(nil, "f", "x", "audio/ogg", "nope.ogg"); err == nil {
		t.Fatal("want error for missing file")
	}
}
