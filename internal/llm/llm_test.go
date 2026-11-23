package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/httpx"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

func init() { httpx.Backoff = time.Millisecond }

func TestRawClipFlexibleJSON(t *testing.T) {
	var r RawClip
	err := json.Unmarshal([]byte(`{"start":85.5,"end":"01:30","virality_score":"77","hashtags":"#a #b,#c","title":"t"}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	if r.Start != 85.5 || r.End != 90 || r.ViralityScore != 77 || !reflect.DeepEqual([]string(r.Hashtags), []string{"#a", "#b", "#c"}) {
		t.Fatalf("%+v", r)
	}
	var d RawClip
	json.Unmarshal([]byte(`{"start":"00:00:01.000","end":"00:00:30.000","hashtags":["#x"],"virality_score":91.6}`), &d)
	if d.ViralityScore != 92 || d.Hashtags[0] != "#x" || d.Start != 1 {
		t.Fatalf("%+v", d)
	}
	var m RawClip
	json.Unmarshal([]byte(`{"start":"0","end":"20","virality_score":"high"}`), &m)
	if m.ViralityScore != 50 {
		t.Fatalf("bad score must default to 50, got %d", m.ViralityScore)
	}
	var missing RawClip
	json.Unmarshal([]byte(`{"start":"0","end":"20"}`), &missing)
	if missing.ViralityScore != 50 {
		t.Fatalf("missing score must default to 50, got %d", missing.ViralityScore)
	}
}

var sents = []transcript.Sentence{
	{Start: 0, End: 10, Text: "One."}, {Start: 10, End: 20, Text: "Two.", Speaker: "S1"},
	{Start: 20, End: 30, Text: "Three."}, {Start: 30, End: 40, Text: "Four."},
}

func TestBuildPrompt(t *testing.T) {
	sys, user := BuildPrompt(sents, SelectOptions{TargetLen: 45, MaxClips: 10})
	if !strings.HasPrefix(sys, "You are a short-form video editor. Given a timestamped transcript, select the best self-contained moments for vertical shorts. Return strict JSON: ") {
		t.Fatalf("system prefix: %q", sys[:80])
	}
	for _, want := range []string{"Target clip length about 45s.", "in the same language as the transcript.", "Return json only, like:", `"virality_score":87`} {
		if !strings.Contains(sys, want) {
			t.Errorf("system missing %q", want)
		}
	}
	if !strings.Contains(user, "[00:00:10.000] (S1) Two.") || !strings.Contains(user, "[00:00:00.000] One.") {
		t.Fatalf("user lines: %q", user)
	}
	sys, _ = BuildPrompt(sents, SelectOptions{TargetLen: 30, Lang: "id"})
	if !strings.Contains(sys, "in Indonesian.") || !strings.Contains(sys, "about 30s") {
		t.Fatalf("lang: %q", sys)
	}
}

type dsServer struct {
	contents []string
	bodies   []map[string]any
}

func (d *dsServer) start(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer dk" {
			t.Errorf("path %s auth %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		var m map[string]any
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &m)
		d.bodies = append(d.bodies, m)
		c := d.contents[min(len(d.bodies)-1, len(d.contents)-1)]
		resp, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": c}}},
			"usage":   map[string]any{"prompt_tokens": 100, "completion_tokens": 20},
		})
		w.Write(resp)
	}))
	t.Cleanup(srv.Close)
	return srv
}

const validContent = `{"clips":[{"start":"00:00:00.000","end":"00:00:30.000","title":"T","hook":"H","caption":"C","hashtags":["#a"],"virality_score":80,"reason":"R"}]}`

func TestDeepSeekRequestShape(t *testing.T) {
	d := &dsServer{contents: []string{validContent}}
	srv := d.start(t)
	clips, usage, err := DeepSeek{APIKey: "dk", Model: "deepseek-flash", BaseURL: srv.URL}.Select(context.Background(), sents, SelectOptions{TargetLen: 45})
	if err != nil || len(clips) != 1 || clips[0].Title != "T" || usage.InputTokens != 100 || usage.OutputTokens != 20 {
		t.Fatalf("clips=%+v usage=%+v err=%v", clips, usage, err)
	}
	b := d.bodies[0]
	if b["model"] != "deepseek-flash" || b["temperature"] != 0.3 || b["max_tokens"] != float64(4000) {
		t.Fatalf("body %v", b)
	}
	if b["response_format"].(map[string]any)["type"] != "json_object" || b["thinking"].(map[string]any)["type"] != "disabled" {
		t.Fatalf("body %v", b)
	}
	msgs := b["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" {
		t.Fatalf("messages %v", msgs)
	}
}

func TestDeepSeekBlankContentRetries(t *testing.T) {
	d := &dsServer{contents: []string{"   ", "not json", validContent}}
	srv := d.start(t)
	clips, usage, err := DeepSeek{APIKey: "dk", Model: "m", BaseURL: srv.URL}.Select(context.Background(), sents, SelectOptions{})
	if err != nil || len(clips) != 1 || len(d.bodies) != 3 || usage.InputTokens != 300 {
		t.Fatalf("err=%v calls=%d usage=%+v", err, len(d.bodies), usage)
	}
	d2 := &dsServer{contents: []string{"   "}}
	srv2 := d2.start(t)
	_, _, err = DeepSeek{APIKey: "dk", Model: "m", BaseURL: srv2.URL}.Select(context.Background(), sents, SelectOptions{})
	if e := apperr.As(err); e.Code != apperr.Provider || e.Provider != "deepseek" || !strings.Contains(e.Message, "DeepSeek returned no clips") {
		t.Fatalf("%+v", e)
	}
}

func TestValidateClampsAndSnaps(t *testing.T) {
	got := Validate([]RawClip{{Start: 9.6, End: 29.4, ViralityScore: 70}}, sents, 40, 10)
	if len(got) != 1 || got[0].StartS != 9.8 || got[0].EndS != 30.2 || got[0].Start != "00:00:09.800" || got[0].DurationS != 20.4 || got[0].Duration != 20 {
		t.Fatalf("%+v", got)
	}
	got = Validate([]RawClip{{Start: 21, End: 500, ViralityScore: 70}}, sents, 40, 10)
	if len(got) != 1 || got[0].StartS != 19.8 || got[0].EndS != 40 {
		t.Fatalf("%+v", got)
	}
}

func TestValidateDropsAndDedupes(t *testing.T) {
	long := make([]transcript.Sentence, 0)
	for i := 0; i < 30; i++ {
		long = append(long, transcript.Sentence{Start: float64(i * 10), End: float64(i*10 + 10)})
	}
	raw := []RawClip{
		{Start: 0, End: 10, ViralityScore: 99, Title: "short"},            // 10.2s -> dropped
		{Start: 0, End: 200, ViralityScore: 98, Title: "long"},            // >180 -> dropped
		{Start: 100, End: 140, ViralityScore: 60, Title: "a"},             // kept
		{Start: 120, End: 160, ViralityScore: 90, Title: "b"},             // overlaps a by 50% -> b wins (higher)
		{Start: 200, End: 230, ViralityScore: 70, Title: "c", Hook: "hc"}, // kept
		{Start: 40, End: 60, ViralityScore: 10},                           // kept but capped by maxClips
		{Start: 50, End: 30, ViralityScore: 80},                           // end before start -> dropped
	}
	got := Validate(raw, long, 300, 2)
	if len(got) != 2 || got[0].Title != "b" || got[1].Title != "c" || got[0].ID != 1 || got[1].ID != 2 {
		t.Fatalf("%+v", got)
	}
	if got[0].Score != 90 || got[0].ViralityScore != 90 || got[1].Hashtags == nil {
		t.Fatalf("%+v", got[0])
	}
	if got := Validate([]RawClip{{Start: 0, End: 20}}, long, 300, 10); got[0].Title != "Clip 1" {
		t.Fatalf("default title: %+v", got[0])
	}
}

func TestFakeClips(t *testing.T) {
	var want []Clip
	b, _ := os.ReadFile("../captions/testdata/fake_clips.json")
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if got := FakeClips(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestValidateDropsUnparseableStamps(t *testing.T) {
	var raw []RawClip
	err := json.Unmarshal([]byte(`[
	  {"start":"62s","end":"00:00:30.000","title":"bad-unit"},
	  {"start":"NaN","end":"00:00:30.000","title":"nan"},
	  {"start":"00:00:10.000","end":"Inf","title":"inf"},
	  {"start":"00:00:10.000","end":"00:00:30.000","title":"ok"}]`), &raw)
	if err != nil {
		t.Fatal(err)
	}
	got := Validate(raw, sents, 40, 10)
	if len(got) != 1 || got[0].Title != "ok" {
		t.Fatalf("only the parseable clip may survive: %+v", got)
	}
}

func TestPromptAsksForChosenCountAcrossVideo(t *testing.T) {
	sys, _ := BuildPrompt(sents, SelectOptions{TargetLen: 45, MaxClips: 20})
	if !strings.Contains(sys, "return 20 clips") || strings.Contains(sys, "6–12") {
		t.Fatalf("prompt must request the chosen count: %s", sys)
	}
	if !strings.Contains(sys, "whole video") {
		t.Fatal("prompt must ask for clips spread across the whole video")
	}
	if sys, _ := BuildPrompt(sents, SelectOptions{}); !strings.Contains(sys, "return 10 clips") {
		t.Fatal("default count is 10")
	}
}

func TestMaxTokensScaleWithClipCount(t *testing.T) {
	if got := maxTokens(10); got != 4000 {
		t.Fatalf("10 clips: %d", got)
	}
	if got := maxTokens(30); got != 11000 {
		t.Fatalf("30 clips: %d", got)
	}
}
