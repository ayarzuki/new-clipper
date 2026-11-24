package llm

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

var speechLines = []Line{{0, "oke guys kita masuk"}, {1.5, "aku harus bilang kamu"}, {3, "-I'm mad?"}, {5, "anjir seru banget"}}

func TestOtherSpeakersParsesLineNumbers(t *testing.T) {
	d := &dsServer{contents: []string{`{"other":[2,"3",3,99,0,"x"]}`}}
	srv := d.start(t)
	other, ok, usage, err := DeepSeek{APIKey: "dk", Model: "m", BaseURL: srv.URL}.OtherSpeakers(context.Background(), speechLines, "id")
	if err != nil || !ok || usage.InputTokens != 100 || usage.OutputTokens != 20 {
		t.Fatalf("ok=%v usage=%+v err=%v", ok, usage, err)
	}
	if !reflect.DeepEqual(other, []int{1, 2}) {
		t.Fatalf("1-based answer must become 0-based, deduped, in range: %v", other)
	}
	b := d.bodies[0]
	if b["temperature"] != 0.0 || b["response_format"].(map[string]any)["type"] != "json_object" {
		t.Fatalf("body %v", b)
	}
	msgs := b["messages"].([]any)
	sys := msgs[0].(map[string]any)["content"].(string)
	user := msgs[1].(map[string]any)["content"].(string)
	for _, want := range []string{"STREAMER", "OTHER", "Indonesian", `{"other"`} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt missing %q", want)
		}
	}
	if !strings.Contains(user, "2. [1.5s] aku harus bilang kamu") || !strings.Contains(user, "3. [3.0s] -I'm mad?") {
		t.Fatalf("user lines: %q", user)
	}
}

func TestOtherSpeakersEmptyListMeansAllStreamer(t *testing.T) {
	d := &dsServer{contents: []string{`{"other":[]}`}}
	srv := d.start(t)
	other, ok, _, err := DeepSeek{APIKey: "dk", Model: "m", BaseURL: srv.URL}.OtherSpeakers(context.Background(), speechLines, "")
	if err != nil || !ok || len(other) != 0 {
		t.Fatalf("other=%v ok=%v err=%v", other, ok, err)
	}
}

func TestOtherSpeakersUnusableAnswer(t *testing.T) {
	d := &dsServer{contents: []string{"   ", "nope", `{"clips":[]}`}}
	srv := d.start(t)
	_, ok, usage, err := DeepSeek{APIKey: "dk", Model: "m", BaseURL: srv.URL}.OtherSpeakers(context.Background(), speechLines, "id")
	if err != nil || ok || len(d.bodies) != 3 || usage.InputTokens != 300 {
		t.Fatalf("an unusable answer is not an error, just not ok: ok=%v calls=%d err=%v", ok, len(d.bodies), err)
	}
}
