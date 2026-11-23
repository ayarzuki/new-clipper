package captions

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/transcript"
	"github.com/ayarzuki/new-clipper/internal/web"
)

type goldenClip struct {
	ID     int     `json:"id"`
	StartS float64 `json:"start_s"`
	EndS   float64 `json:"end_s"`
	Hook   string  `json:"hook"`
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func templates(t *testing.T) []Template {
	t.Helper()
	ts, err := LoadTemplates(web.TemplatesJSON)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func TestTemplatesEmbedded(t *testing.T) {
	ts := templates(t)
	want := []string{"bold-pop", "karaoke-classic", "neon-glow", "minimal-clean", "hype-emoji", "typewriter", "boxed-news", "gradient-influencer"}
	if len(ts) != len(want) {
		t.Fatalf("got %d templates", len(ts))
	}
	for i, tp := range ts {
		if tp.ID != want[i] || tp.ASS.MarginV != 520 {
			t.Errorf("template %d: %s margin %d", i, tp.ID, tp.ASS.MarginV)
		}
	}
}

func TestFindFallback(t *testing.T) {
	tp := Find(templates(t), "nope")
	if tp.ID != "karaoke-classic" || tp.ASS.Fontsize != 108 || tp.ASS.WordsPerCue != 3 {
		t.Fatalf("got %+v", tp)
	}
	if Find(templates(t), "bold-pop").ID != "bold-pop" {
		t.Fatal("known id must be found")
	}
}

func fixtures(t *testing.T) ([]goldenClip, []transcript.Sentence) {
	var clips []goldenClip
	var sents []transcript.Sentence
	readJSON(t, "testdata/fake_clips.json", &clips)
	readJSON(t, "../transcript/testdata/fake_transcript.json", &sents)
	return clips, sents
}

func TestBuildASSMatchesPython(t *testing.T) {
	clips, sents := fixtures(t)
	n := 0
	for _, tp := range templates(t) {
		for _, c := range clips {
			want, err := os.ReadFile(fmt.Sprintf("testdata/ass/%s_%d.ass", tp.ID, c.ID))
			if err != nil {
				t.Fatal(err)
			}
			got := BuildASS(ASSInput{Hook: c.Hook, ClipStart: c.StartS, ClipEnd: c.EndS, Sentences: sents, Template: tp, HookWindow: 3.0})
			if got != string(want) {
				gl, wl := strings.Split(got, "\n"), strings.Split(string(want), "\n")
				for i := range min(len(gl), len(wl)) {
					if gl[i] != wl[i] {
						t.Fatalf("%s clip %d line %d:\n got: %q\nwant: %q", tp.ID, c.ID, i+1, gl[i], wl[i])
					}
				}
				t.Fatalf("%s clip %d: line count %d vs %d", tp.ID, c.ID, len(gl), len(wl))
			}
			n++
		}
	}
	if n != 24 {
		t.Fatalf("compared %d goldens", n)
	}
}

func TestBuildASSFontMapAndHookWindow(t *testing.T) {
	clips, sents := fixtures(t)
	c := clips[0]
	got := BuildASS(ASSInput{Hook: c.Hook, ClipStart: c.StartS, ClipEnd: c.EndS, Sentences: sents,
		Template: Find(templates(t), "karaoke-classic"), HookWindow: 4.25, FontMap: MapFont})
	if !strings.Contains(got, "Style: Default,Liberation Sans,108,") || !strings.Contains(got, "Style: Hook,Liberation Sans,84,") {
		t.Fatalf("font map not applied:\n%s", got[:600])
	}
	if !strings.Contains(got, "Dialogue: 1,0:00:00.00,0:00:04.25,Hook,") {
		t.Fatal("hook window not applied")
	}
}

func TestMapFont(t *testing.T) {
	cases := map[string]string{"Arial": "Liberation Sans", "Helvetica": "Liberation Sans", "Trebuchet MS": "Liberation Sans",
		"Courier New": "Liberation Mono", "Impact": "Anton", "Comic Sans": "Liberation Sans"}
	for in, want := range cases {
		if got := MapFont(in); got != want {
			t.Errorf("MapFont(%q) = %q", in, got)
		}
	}
}

func TestBuildASSSanitizesText(t *testing.T) {
	sents := []transcript.Sentence{{Start: 0, End: 2, Text: "x", Words: []transcript.Word{{Word: `a{\b}c`, Start: 0.5, End: 1}}}}
	got := BuildASS(ASSInput{Hook: `Rule {1}\N now` + "\nok", ClipStart: 0, ClipEnd: 2, Sentences: sents,
		Template: Find(templates(t), "karaoke-classic"), HookWindow: 3})
	if !strings.Contains(got, `{\fade(200,300)}Rule (1)/N now ok`+"\n") {
		t.Fatalf("hook not sanitized:\n%s", got)
	}
	if !strings.Contains(got, `{\k50}a(/b)c`) {
		t.Fatalf("word not sanitized:\n%s", got)
	}
}

var tagRe = regexp.MustCompile(`\{[^}]*\}`)

func TestBuildASSSentenceSafeCues(t *testing.T) {
	for _, tp := range templates(t) {
		for id := 1; id <= 3; id++ {
			b, _ := os.ReadFile(fmt.Sprintf("testdata/ass/%s_%d.ass", tp.ID, id))
			for _, line := range strings.Split(string(b), "\n") {
				if !strings.Contains(line, ",Default,") {
					continue
				}
				text := tagRe.ReplaceAllString(line[strings.LastIndex(line, ",,")+2:], "")
				for _, p := range []string{". ", "? ", "! "} {
					if strings.Contains(text, p) {
						t.Errorf("%s_%d cue spans a sentence: %q", tp.ID, id, text)
					}
				}
			}
		}
	}
}

func TestBuildSRTDemoClip(t *testing.T) {
	var sents []transcript.Sentence
	readJSON(t, "testdata/demo/transcript.json", &sents)
	var meta struct {
		Clips []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		} `json:"clips"`
	}
	readJSON(t, "testdata/demo/metadata.json", &meta)
	got := BuildSRT(sents, meta.Clips[0].Start, meta.Clips[0].End)
	if !strings.HasPrefix(got, "1\n00:00:00") || !strings.HasSuffix(got, "\n") {
		t.Fatalf("got %q", got)
	}
	if got := BuildSRT(sents, 10000, 10030); got != "1\n00:00:00,000 --> 00:00:30,000\n[No dialogue]\n" {
		t.Fatalf("fallback: %q", got)
	}
}

func TestBuildSRTGuardsZeroLength(t *testing.T) {
	sents := []transcript.Sentence{{Start: 5, End: 5, Text: " hi "}}
	got := BuildSRT(sents, 4.9, 10)
	if got != "1\n00:00:00,100 --> 00:00:01,100\nhi\n" {
		t.Fatalf("got %q", got)
	}
}

func TestBuildASSDropEmoji(t *testing.T) {
	clips, sents := fixtures(t)
	c := clips[0]
	in := ASSInput{Hook: c.Hook, ClipStart: c.StartS, ClipEnd: c.EndS, Sentences: sents, Template: Find(templates(t), "hype-emoji"), HookWindow: 3}
	if !strings.Contains(BuildASS(in), "🔥") {
		t.Fatal("parity output must keep the emoji")
	}
	in.DropEmoji = true
	if strings.Contains(BuildASS(in), "🔥") {
		t.Fatal("DropEmoji must remove the emoji prefix (bundled fonts have no emoji glyph)")
	}
}

func TestBuildASSMarginOverride(t *testing.T) {
	clips, sents := fixtures(t)
	c := clips[0]
	got := BuildASS(ASSInput{Hook: c.Hook, ClipStart: c.StartS, ClipEnd: c.EndS, Sentences: sents,
		Template: Find(templates(t), "karaoke-classic"), HookWindow: 3, MarginV: 780})
	if !strings.Contains(got, ",40,40,780,1\n") {
		t.Fatalf("MarginV override not applied:\n%s", got[:700])
	}
}
