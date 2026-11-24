package pipeline

import (
	"context"
	"os"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

type stubSpeech struct {
	other []int
	ok    bool
	calls int
	got   []llm.Line
}

func (s *stubSpeech) OtherSpeakers(_ context.Context, lines []llm.Line, _ string) ([]int, bool, llm.Usage, error) {
	s.calls++
	s.got = lines
	return s.other, s.ok, llm.Usage{InputTokens: 50, OutputTokens: 5}, nil
}

func words(start float64, ws ...string) []transcript.Word {
	out := make([]transcript.Word, len(ws))
	for i, w := range ws {
		out[i] = transcript.Word{Word: w, Start: start + float64(i)*0.5, End: start + float64(i)*0.5 + 0.4}
	}
	return out
}

var streamSents = []transcript.Sentence{
	{Start: 0, End: 1.4, Text: "before the clip", Words: words(0, "before", "the", "clip")},
	{Start: 10, End: 11.9, Text: "belonde kan -I'm mad?", Words: words(10, "belonde", "kan", "-I'm", "mad?")},
	{Start: 15, End: 15.9, Text: "-Kamu marah?", Words: words(15, "-Kamu", "marah?")},
	{Start: 17, End: 17.9, Text: "anjir seru", Words: words(17, "anjir", "seru")},
}

func texts(ss []transcript.Sentence) []string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Text)
	}
	return out
}

func TestClipLinesSplitAtSpeakerDash(t *testing.T) {
	got := texts(clipLines(streamSents, 5, 20))
	want := []string{"belonde kan", "-I'm mad?", "-Kamu marah?", "anjir seru"}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%q", got)
		}
	}
}

func TestCaptionSentencesKeepOnlyTheStreamer(t *testing.T) {
	ctx := context.Background()
	j := newJob(t, job.Options{Lang: "id"})
	j.Update(func(m *job.Manifest) { m.Layout = "split" })
	sp := &stubSpeech{other: []int{1, 2}, ok: true}
	d := Deps{Speech: sp}
	c := llm.Clip{ID: 3, StartS: 5, EndS: 20}
	got, err := captionSentences(ctx, j, d, j.Snapshot(), c, streamSents)
	if err != nil {
		t.Fatal(err)
	}
	if tx := texts(got); len(tx) != 2 || tx[0] != "belonde kan" || tx[1] != "anjir seru" {
		t.Fatalf("kept %q", tx)
	}
	if len(sp.got) != 4 || sp.got[0].Start != 5 || sp.got[1].Text != "-I'm mad?" {
		t.Fatalf("lines sent: %+v", sp.got)
	}
	if u := j.Snapshot().Usage; u.LLMInputTokens != 50 || u.LLMOutputTokens != 5 {
		t.Fatalf("usage %+v", u)
	}
	again, err := captionSentences(ctx, j, d, j.Snapshot(), c, streamSents)
	if err != nil || sp.calls != 1 || len(again) != 2 {
		t.Fatalf("a resume must reuse the cached labels: calls=%d kept=%d err=%v", sp.calls, len(again), err)
	}
	moved := c
	moved.EndS = 16
	if _, err := captionSentences(ctx, j, d, j.Snapshot(), moved, streamSents); err != nil || sp.calls != 2 {
		t.Fatalf("a changed clip window must be labelled again: calls=%d", sp.calls)
	}
}

func TestCaptionSentencesKeepEverythingWhenLabelsUnusable(t *testing.T) {
	j := newJob(t, job.Options{})
	j.Update(func(m *job.Manifest) { m.Layout = "split" })
	sp := &stubSpeech{ok: false}
	c := llm.Clip{ID: 1, StartS: 5, EndS: 20}
	got, err := captionSentences(context.Background(), j, Deps{Speech: sp}, j.Snapshot(), c, streamSents)
	if err != nil || len(got) != len(streamSents) {
		t.Fatalf("kept %d err=%v", len(got), err)
	}
	if _, err := os.Stat(j.Path("clips/01.speech.json")); err == nil {
		t.Fatal("unusable labels must not be cached, so a resume asks again")
	}
}

func TestStreamerOnlyMode(t *testing.T) {
	cases := []struct {
		captions, layout string
		want             bool
	}{
		{"", "split", true}, {"auto", "split", true}, {"auto", "center", false}, {"", "", false},
		{"all", "split", false}, {"streamer", "center", true},
	}
	for _, c := range cases {
		m := job.Manifest{Layout: c.layout}
		m.Options.Captions = c.captions
		if got := streamerOnly(m); got != c.want {
			t.Errorf("captions=%q layout=%q: got %v", c.captions, c.layout, got)
		}
	}
	j := newJob(t, job.Options{Captions: "all"})
	j.Update(func(m *job.Manifest) { m.Layout = "split" })
	sp := &stubSpeech{other: []int{0}, ok: true}
	got, _ := captionSentences(context.Background(), j, Deps{Speech: sp}, j.Snapshot(), llm.Clip{ID: 1, StartS: 5, EndS: 20}, streamSents)
	if sp.calls != 0 || len(got) != len(streamSents) {
		t.Fatal("--captions all must not filter")
	}
}
