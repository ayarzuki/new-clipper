package asr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/httpx"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

func init() { httpx.Backoff = time.Millisecond }

func audioFile(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "audio.ogg")
	os.WriteFile(p, []byte("OggS-fake-audio"), 0o644)
	return p
}

type captured struct {
	path, model, auth string
	fields            map[string][]string
	fileField         string
}

func server(t *testing.T, resp string, c *captured) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path, c.model, c.auth = r.URL.Path, r.Header.Get("model"), r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		c.fields = r.MultipartForm.Value
		for k := range r.MultipartForm.File {
			c.fileField = k
		}
		w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	return srv
}

const fishResp = `{"text":"<|speaker:0|>Hi there.","duration":2.5,
 "segments":[{"text":"<|speaker:0|>Hi","start":0.1,"end":0.4},{"text":" there.","start":0.5,"end":0.9},{"text":" ","start":0.9,"end":0.9}],
 "speaker_turns":[{"speaker":"speaker:0","text":"Hi there.","start":0,"end":1}],"language":"en"}`

func TestFishRequestShape(t *testing.T) {
	var c captured
	srv := server(t, fishResp, &c)
	f := Fish{APIKey: "k", Model: "transcribe-1-pro", BaseURL: srv.URL}
	if _, err := f.Transcribe(context.Background(), audioFile(t), "id"); err != nil {
		t.Fatal(err)
	}
	if c.path != "/v1/asr" || c.model != "transcribe-1-pro" || c.auth != "Bearer k" || c.fileField != "audio" {
		t.Fatalf("%+v", c)
	}
	if c.fields["ignore_timestamps"][0] != "false" || c.fields["tag_audio_events"][0] != "false" || c.fields["language"][0] != "id" {
		t.Fatalf("fields %v", c.fields)
	}
	if f.Name() != "fish" || f.MaxChunkSeconds() != 3300 {
		t.Fatal("name/limit")
	}
}

func TestFishOmitsEmptyLanguage(t *testing.T) {
	var c captured
	srv := server(t, fishResp, &c)
	Fish{APIKey: "k", Model: "m", BaseURL: srv.URL}.Transcribe(context.Background(), audioFile(t), "")
	if _, ok := c.fields["language"]; ok {
		t.Fatal("language must be omitted when empty")
	}
}

func TestFishParsesWordsAndTurns(t *testing.T) {
	var c captured
	srv := server(t, fishResp, &c)
	r, err := Fish{APIKey: "k", Model: "m", BaseURL: srv.URL}.Transcribe(context.Background(), audioFile(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Words) != 2 || r.Words[0].Word != "Hi" || r.Words[1].Word != "there." || r.Words[0].Start != 0.1 {
		t.Fatalf("words %+v", r.Words)
	}
	if len(r.Turns) != 1 || r.Turns[0].Speaker != "speaker:0" || r.AudioSeconds != 2.5 || r.Language != "en" || len(r.Raw) == 0 {
		t.Fatalf("%+v", r)
	}
}

func TestFishInvalidJSON(t *testing.T) {
	var c captured
	srv := server(t, "not json", &c)
	_, err := Fish{APIKey: "k", Model: "m", BaseURL: srv.URL}.Transcribe(context.Background(), audioFile(t), "")
	if e := apperr.As(err); e.Code != apperr.Provider || !strings.Contains(e.Message, "Fish ASR returned invalid JSON") {
		t.Fatalf("%+v", e)
	}
}

func TestGroqRequestShape(t *testing.T) {
	var c captured
	srv := server(t, `{"segments":[],"words":[],"duration":1}`, &c)
	g := Groq{APIKey: "g", BaseURL: srv.URL}
	g.Transcribe(context.Background(), audioFile(t), "en")
	if c.path != "/openai/v1/audio/transcriptions" || c.auth != "Bearer g" || c.fileField != "file" {
		t.Fatalf("%+v", c)
	}
	f := c.fields
	if f["model"][0] != "whisper-large-v3-turbo" || f["response_format"][0] != "verbose_json" ||
		!reflect.DeepEqual(f["timestamp_granularities[]"], []string{"word", "segment"}) || f["language"][0] != "en" {
		t.Fatalf("fields %v", f)
	}
	if g.Name() != "groq" || g.MaxChunkSeconds() != 1200 {
		t.Fatal("name/limit")
	}
}

func TestGroqTopLevelWords(t *testing.T) {
	var c captured
	srv := server(t, `{"segments":[{"start":0,"end":2,"text":" Hello world."}],
	  "words":[{"word":"Hello","start":0,"end":0.8},{"word":"world","start":0.9,"end":1.6}],"duration":2,"language":"english"}`, &c)
	r, err := Groq{APIKey: "g", BaseURL: srv.URL}.Transcribe(context.Background(), audioFile(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Words) != 2 || len(r.Segments) != 1 || r.Segments[0].Text != " Hello world." || r.AudioSeconds != 2 {
		t.Fatalf("%+v", r)
	}
}

func TestGroqPerSegmentWordsFallback(t *testing.T) {
	var c captured
	srv := server(t, `{"segments":[{"start":0,"end":2,"text":"Hi.","words":[{"word":"Hi.","start":0,"end":0.5}]}],"duration":2}`, &c)
	r, _ := Groq{APIKey: "g", BaseURL: srv.URL}.Transcribe(context.Background(), audioFile(t), "")
	if len(r.Words) != 1 || r.Words[0].Word != "Hi." {
		t.Fatalf("%+v", r.Words)
	}
}

func TestFakeMatchesPythonGolden(t *testing.T) {
	r, err := Fake{}.Transcribe(context.Background(), "ignored", "")
	if err != nil {
		t.Fatal(err)
	}
	got := transcript.Build(r.Words, r.Segments, r.Turns)
	var want []transcript.Sentence
	b, _ := os.ReadFile("../transcript/testdata/fake_transcript.json")
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		for i := range min(len(got), len(want)) {
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Fatalf("sentence %d:\n got %+v\nwant %+v", i, got[i], want[i])
			}
		}
		t.Fatalf("len %d vs %d", len(got), len(want))
	}
	if r.AudioSeconds != 150 || (Fake{}).Name() != "fake" {
		t.Fatalf("%+v", r.AudioSeconds)
	}
}
