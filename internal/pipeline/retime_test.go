package pipeline

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/asr"
	"github.com/ayarzuki/new-clipper/internal/config"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/media"
	"github.com/ayarzuki/new-clipper/internal/testutil"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

// stubRetime returns words timed from the start of the audio it is given.
type stubRetime struct {
	words []transcript.Word
	err   error
	calls int
	lang  string
	heard bool
}

func (s *stubRetime) Name() string             { return "fish" }
func (s *stubRetime) MaxChunkSeconds() float64 { return 3300 }
func (s *stubRetime) Transcribe(_ context.Context, audio, lang string) (asr.Result, error) {
	s.calls++
	s.lang = lang
	if st, err := os.Stat(audio); err == nil && st.Size() > 0 {
		s.heard = true
	}
	if s.err != nil {
		return asr.Result{}, s.err
	}
	return asr.Result{Words: s.words, AudioSeconds: 6}, nil
}

func retimeJob(t *testing.T) (*job.Job, Deps) {
	t.Helper()
	testutil.RequireFFmpeg(t)
	j := newJob(t, job.Options{Lang: "id"})
	r := media.NewRunner(nil)
	tone := j.Path("tone.mp3")
	if err := r.SynthTone(context.Background(), tone, 12); err != nil {
		t.Fatal(err)
	}
	if err := r.ExtractAudio(context.Background(), tone, j.Path("audio.ogg")); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(j.Path("clips"), 0o755)
	return j, Deps{Media: r}
}

var phraseSents = []transcript.Sentence{
	{Start: 4, End: 8, Text: "halo guys siap", Words: words(4, "halo", "guys", "siap")},
}

func TestClipTranscriptRetimesWordsForTheClip(t *testing.T) {
	ctx := context.Background()
	j, d := retimeJob(t)
	rt := &stubRetime{words: []transcript.Word{
		{Word: "sebelum", Start: 0.2, End: 0.8}, // 4.2-4.8: before the clip
		{Word: "viewer", Start: 0.7, End: 1.2},  // 4.7-5.2: mostly before the clip
		{Word: "halo", Start: 1.5, End: 1.9},
		{Word: "guys.", Start: 2.0, End: 2.4},
		{Word: "siap", Start: 3.6, End: 4.0},
		{Word: "sesudah", Start: 5.4, End: 5.9}, // 9.4-9.9: after the clip
	}}
	d.Retime = rt
	c := llm.Clip{ID: 2, StartS: 5, EndS: 9}
	got, err := clipTranscript(ctx, j, d, j.Snapshot(), c, phraseSents)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.heard || rt.lang != "id" {
		t.Fatalf("provider must get the clip's audio and language: heard=%v lang=%q", rt.heard, rt.lang)
	}
	if tx := texts(got); len(tx) != 2 || tx[0] != "halo guys." || tx[1] != "siap" {
		t.Fatalf("sentences %q", tx)
	}
	if w := got[0].Words[0]; w.Start != 5.5 || w.End != 5.9 {
		t.Fatalf("words must be shifted to source time: %+v", w)
	}
	if u := j.Snapshot().Usage; u.ASRAudioS != 6 {
		t.Fatalf("usage %+v", u)
	}
	if _, err := os.Stat(j.Path("clips/02.words.ogg")); err == nil {
		t.Fatal("the cut audio must be removed")
	}

	again, err := clipTranscript(ctx, j, d, j.Snapshot(), c, phraseSents)
	if err != nil || rt.calls != 1 || len(again) != 2 {
		t.Fatalf("second render must reuse clips/02.words.json: calls=%d %v", rt.calls, err)
	}
	c.EndS = 10
	if _, err := clipTranscript(ctx, j, d, j.Snapshot(), c, phraseSents); err != nil || rt.calls != 2 {
		t.Fatalf("a changed clip window must transcribe again: calls=%d %v", rt.calls, err)
	}
}

func TestClipTranscriptKeepsTranscriptWhenProviderFails(t *testing.T) {
	ctx := context.Background()
	j, d := retimeJob(t)
	rt := &stubRetime{err: errors.New("fish: HTTP 402")}
	d.Retime = rt
	c := llm.Clip{ID: 1, StartS: 5, EndS: 9}
	for i := 0; i < 2; i++ {
		got, err := clipTranscript(ctx, j, d, j.Snapshot(), c, phraseSents)
		if err != nil || len(got) != 1 || got[0].Text != "halo guys siap" {
			t.Fatalf("a failed call must keep the transcript: %q %v", texts(got), err)
		}
	}
	if rt.calls != 2 {
		t.Fatalf("a failure must not be cached: calls=%d", rt.calls)
	}
	if w := j.Snapshot().Warnings; len(w) != 1 || !strings.Contains(w[0], "fish") {
		t.Fatalf("want one warning naming the provider: %q", w)
	}
}

func TestClipTranscriptWithoutRetimeIsUnchanged(t *testing.T) {
	j := newJob(t, job.Options{})
	got, err := clipTranscript(context.Background(), j, Deps{}, j.Snapshot(), llm.Clip{ID: 1, StartS: 5, EndS: 9}, phraseSents)
	if err != nil || len(got) != 1 || got[0].Text != "halo guys siap" {
		t.Fatalf("%q %v", texts(got), err)
	}
}

func TestNewDepsRetimesLocalTranscriptsWithACloudKey(t *testing.T) {
	cases := []struct {
		cfg  config.Config
		asr  string
		want string
	}{
		{config.Config{FishAPIKey: "f", DeepSeekAPIKey: "d"}, "local", "fish"},
		{config.Config{GroqAPIKey: "g", DeepSeekAPIKey: "d"}, "local", "groq"},
		{config.Config{DeepSeekAPIKey: "d"}, "local", ""},
		{config.Config{FishAPIKey: "f", DeepSeekAPIKey: "d"}, "fish", ""},
		{config.Config{FishAPIKey: "f", DeepSeekAPIKey: "d"}, "auto", ""},
	}
	for _, c := range cases {
		d, _, err := NewDeps(c.cfg, job.Options{ASR: c.asr, HookVoice: "off"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if d.Retime != nil {
			got = d.Retime.Name()
		}
		if got != c.want {
			t.Fatalf("asr %s with %+v: retime %q, want %q", c.asr, c.cfg, got, c.want)
		}
	}
}
