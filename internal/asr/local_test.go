package asr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

func TestParseFFmpegWhisper(t *testing.T) {
	out := `{"start":4000,"end":6000,"text":"Nah, karena kita"}
{"start":6000,"end":6000,"text":"  "}
{"start":6000,"end":9000,"text":"Lucia, ya."}
`
	segs, words, err := parseFFmpegWhisper([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 2 || segs[0].Start != 4 || segs[0].End != 6 || segs[0].Text != "Nah, karena kita" || segs[1].Text != "Lucia, ya." {
		t.Fatalf("segments %+v", segs)
	}
	if len(words) != 5 || words[0].Word != "Nah," || words[0].Start != 4 || words[2].End != 6 || words[4].Word != "ya." || words[4].End != 9 {
		t.Fatalf("words %+v", words)
	}
	for i := 1; i < len(words); i++ {
		if words[i].Start < words[i-1].End-1e-9 || words[i].End <= words[i].Start {
			t.Fatalf("word timings must be increasing and non-empty: %+v", words)
		}
	}
	if len(segs[0].Words) != 3 {
		t.Fatalf("segment words %+v", segs[0].Words)
	}
	if _, _, err := parseFFmpegWhisper([]byte("{bad")); err == nil {
		t.Fatal("invalid JSON must error")
	}
}

func TestParseWhisperCLI(t *testing.T) {
	out := `{"result":{"language":"id"},"transcription":[
	 {"offsets":{"from":0,"to":320},"text":" Halo"},
	 {"offsets":{"from":320,"to":400},"text":","},
	 {"offsets":{"from":400,"to":900},"text":" semua"},
	 {"offsets":{"from":900,"to":950},"text":"."},
	 {"offsets":{"from":950,"to":960},"text":" [_TT_50]"},
	 {"offsets":{"from":1000,"to":1500},"text":" Ayo"}]}`
	words, lang, err := parseWhisperCLI([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if lang != "id" || len(words) != 3 || words[0].Word != "Halo," || words[0].End != 0.4 || words[1].Word != "semua." || words[2].Word != "Ayo" || words[2].Start != 1 {
		t.Fatalf("lang %q words %+v", lang, words)
	}
}

func TestFilterValueEscape(t *testing.T) {
	if got := filterValue(`C:\Users\a b\models\ggml-small.bin`); got != `'C\:/Users/a b/models/ggml-small.bin'` {
		t.Fatalf("got %s", got)
	}
	if got := filterValue(`it's.bin`); got != `'it'\''s.bin'` {
		t.Fatalf("got %s", got)
	}
}

func TestResolveModelDownloadsOnce(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/ggml-small-q5_1.bin" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("model-bytes"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	p, err := ResolveModel(context.Background(), "small-q5_1", dir, srv.URL, nil)
	if err != nil || p != filepath.Join(dir, "ggml-small-q5_1.bin") {
		t.Fatalf("%s %v", p, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "model-bytes" {
		t.Fatal("model not written")
	}
	if _, err := ResolveModel(context.Background(), "small-q5_1", dir, srv.URL, nil); err != nil || hits != 1 {
		t.Fatalf("second resolve must not download again: hits=%d err=%v", hits, err)
	}
	explicit := filepath.Join(dir, "custom.bin")
	os.WriteFile(explicit, []byte("x"), 0o644)
	if p, err := ResolveModel(context.Background(), explicit, dir, srv.URL, nil); err != nil || p != explicit {
		t.Fatalf("explicit path: %s %v", p, err)
	}
	if _, err := ResolveModel(context.Background(), "nope", dir, srv.URL, nil); apperr.As(err).Code != apperr.Config {
		t.Fatalf("unknown model must be a config error, got %v", err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(m) != 0 {
		t.Fatalf("partial download left: %v", m)
	}
}

func buildFakeWhisperCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "whisper-cli")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "./testdata/fakewhispercli").CombinedOutput(); err != nil {
		t.Fatalf("build fake whisper-cli: %v\n%s", err, out)
	}
	return bin
}

func TestLocalCLIBackend(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil || testing.Short() {
		t.Skip("needs ffmpeg")
	}
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.ogg")
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=2",
		"-ac", "1", "-ar", "16000", "-c:a", "libopus", audio).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	model := filepath.Join(dir, "model.bin")
	os.WriteFile(model, []byte("x"), 0o644)
	l := Local{Backend: "cli", CLI: buildFakeWhisperCLI(t), FFmpeg: "ffmpeg", Model: model, Threads: 2}
	r, err := l.Transcribe(context.Background(), audio, "id")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Words) != 2 || r.Words[0].Word != "Halo," || r.Language != "id" || r.AudioSeconds < 1.9 {
		t.Fatalf("%+v", r)
	}
	if l.Name() != "local" || !strings.Contains(string(r.Raw), "transcription") {
		t.Fatalf("name %s raw %s", l.Name(), r.Raw)
	}
}

// TestLocalFFmpegBackendReal runs the real ffmpeg whisper filter when both a
// model and a speech sample are provided (WHISPER_TEST_MODEL, WHISPER_TEST_AUDIO).
func TestLocalFFmpegBackendReal(t *testing.T) {
	model, audio := os.Getenv("WHISPER_TEST_MODEL"), os.Getenv("WHISPER_TEST_AUDIO")
	if model == "" || audio == "" || testing.Short() {
		t.Skip("set WHISPER_TEST_MODEL and WHISPER_TEST_AUDIO to run")
	}
	l := Local{Backend: "ffmpeg", FFmpeg: "ffmpeg", Model: model}
	r, err := l.Transcribe(context.Background(), audio, "id")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Segments) < 5 || len(r.Words) < 20 || r.AudioSeconds < 25 {
		t.Fatalf("transcript must cover the whole sample (30 s of speech): %d segments, %d words, until %.1fs",
			len(r.Segments), len(r.Words), r.AudioSeconds)
	}
	t.Logf("%d segments, first: %q", len(r.Segments), r.Segments[0].Text)
}
