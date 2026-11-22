package asr

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

func words(starts ...float64) []transcript.Word {
	out := make([]transcript.Word, len(starts))
	for i, s := range starts {
		out[i] = transcript.Word{Word: "w", Start: s, End: s + 0.3}
	}
	return out
}

func starts(ws []transcript.Word) []float64 {
	out := make([]float64, len(ws))
	for i, w := range ws {
		out[i] = w.Start
	}
	return out
}

func eq(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestMergeChunksOffsetsAndDedupe(t *testing.T) {
	parts := []Result{{Words: words(10, 1199, 1201)}, {Words: words(0.5, 2)}}
	got := MergeChunks(parts, []float64{0, 1200})
	if want := []float64{10, 1199, 1200.5, 1202}; !eq(starts(got.Words), want) {
		t.Fatalf("got %v want %v", starts(got.Words), want)
	}
	if got.Words[2].End != 1200.8 {
		t.Fatalf("end not shifted: %v", got.Words[2].End)
	}
}

func TestMergeChunksSegmentsAndTurns(t *testing.T) {
	parts := []Result{
		{Segments: []transcript.Sentence{{Start: 5, End: 8, Text: "a", Words: words(5)}, {Start: 1201, End: 1203, Text: "dup"}},
			Turns: []transcript.SpeakerTurn{{Speaker: "speaker:0", Start: 0, End: 900}, {Speaker: "speaker:0", Start: 1201, End: 1203}}, Language: "id"},
		{Segments: []transcript.Sentence{{Start: 1, End: 3, Text: "b", Words: words(1.5)}},
			Turns: []transcript.SpeakerTurn{{Speaker: "speaker:1", Start: 0.5, End: 9}}},
	}
	got := MergeChunks(parts, []float64{0, 1200})
	if len(got.Segments) != 2 || got.Segments[1].Text != "b" || got.Segments[1].Start != 1201 || got.Segments[1].Words[0].Start != 1201.5 {
		t.Fatalf("segments %+v", got.Segments)
	}
	if len(got.Turns) != 2 || got.Turns[1].Start != 1200.5 || got.Language != "id" {
		t.Fatalf("turns %+v lang %q", got.Turns, got.Language)
	}
}

type stubProvider struct {
	max   float64
	calls []string
	res   func(i int) Result
}

func (s *stubProvider) Name() string             { return "stub" }
func (s *stubProvider) MaxChunkSeconds() float64 { return s.max }
func (s *stubProvider) Transcribe(_ context.Context, path, _ string) (Result, error) {
	s.calls = append(s.calls, path)
	return s.res(len(s.calls) - 1), nil
}

type splitCall struct{ start, dur float64 }

func TestTranscribeChunkedSingleCall(t *testing.T) {
	dir := t.TempDir()
	p := &stubProvider{max: 1200, res: func(int) Result { return Result{Words: words(1), AudioSeconds: 600, Raw: []byte(`{"x":1}`)} }}
	split := func(context.Context, string, string, float64, float64) error {
		t.Fatal("splitter must not run")
		return nil
	}
	r, err := TranscribeChunked(context.Background(), p, "audio.ogg", 600, "", dir, split)
	if err != nil || len(p.calls) != 1 || p.calls[0] != "audio.ogg" || r.AudioSeconds != 600 {
		t.Fatalf("err=%v calls=%v", err, p.calls)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "asr_raw", "chunk_00.json")); err != nil || string(b) != `{"x":1}` {
		t.Fatalf("raw: %q %v", b, err)
	}
}

func TestTranscribeChunkedSplits(t *testing.T) {
	dir := t.TempDir()
	p := &stubProvider{max: 1200, res: func(i int) Result { return Result{Words: words(1), AudioSeconds: 1203} }}
	var calls []splitCall
	split := func(_ context.Context, src, dst string, start, dur float64) error {
		calls = append(calls, splitCall{start, dur})
		return os.WriteFile(dst, []byte("x"), 0o644)
	}
	r, err := TranscribeChunked(context.Background(), p, "audio.ogg", 2500, "", dir, split)
	if err != nil {
		t.Fatal(err)
	}
	want := []splitCall{{0, 1203}, {1200, 1203}, {2400, 100}}
	if len(calls) != 3 || calls[0] != want[0] || calls[1] != want[1] || calls[2] != want[2] {
		t.Fatalf("split calls %v", calls)
	}
	if len(p.calls) != 3 || filepath.Base(p.calls[2]) != "chunk_02.ogg" || r.AudioSeconds != 3609 {
		t.Fatalf("calls %v audio %v", p.calls, r.AudioSeconds)
	}
	if want := []float64{1, 1201, 2401}; !eq(starts(r.Words), want) {
		t.Fatalf("words %v", starts(r.Words))
	}
	for i := 0; i < 3; i++ {
		if _, err := os.Stat(filepath.Join(dir, "asr_raw", "chunk_0"+string(rune('0'+i))+".json")); err != nil {
			t.Fatalf("raw %d missing", i)
		}
	}
}

func TestTranscribeChunkedNoWordsIsNoSpeech(t *testing.T) {
	p := &stubProvider{max: 1200, res: func(int) Result { return Result{Segments: []transcript.Sentence{{Text: "  "}}} }}
	_, err := TranscribeChunked(context.Background(), p, "a.ogg", 10, "", t.TempDir(), nil)
	if e := apperr.As(err); e.Code != apperr.NoSpeech || e.Provider != "stub" {
		t.Fatalf("got %+v", e)
	}
}

func TestTranscribeChunkedReusesFinishedChunks(t *testing.T) {
	dir := t.TempDir()
	split := func(_ context.Context, src, dst string, start, dur float64) error {
		return os.WriteFile(dst, []byte("x"), 0o644)
	}
	p := &stubProvider{max: 1200, res: func(i int) Result { return Result{Words: words(1), AudioSeconds: 1203} }}
	if _, err := TranscribeChunked(context.Background(), p, "audio.ogg", 2500, "", dir, split); err != nil {
		t.Fatal(err)
	}
	if len(p.calls) != 3 {
		t.Fatalf("first run: %d calls", len(p.calls))
	}
	os.Remove(filepath.Join(dir, "asr_chunks", "chunk_02.stub.result.json"))
	p2 := &stubProvider{max: 1200, res: func(i int) Result { return Result{Words: words(5), AudioSeconds: 100} }}
	r, err := TranscribeChunked(context.Background(), p2, "audio.ogg", 2500, "", dir, split)
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.calls) != 1 || filepath.Base(p2.calls[0]) != "chunk_02.ogg" {
		t.Fatalf("resume must only transcribe the unfinished chunk, calls %v", p2.calls)
	}
	if want := []float64{1, 1201, 2405}; !eq(starts(r.Words), want) {
		t.Fatalf("merged words %v", starts(r.Words))
	}
}
