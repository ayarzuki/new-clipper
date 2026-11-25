package transcript

import "testing"

func w(text string, s, e float64) Word { return Word{Word: text, Start: s, End: e} }

func texts(ss []Sentence) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = s.Text
	}
	return out
}

func TestGroupBreaksOnPunctuation(t *testing.T) {
	got := Group([]Word{w("Hello", 0, 0.3), w("there.", 0.35, 0.6), w("Next", 0.65, 0.9)})
	if len(got) != 2 || got[0].Text != "Hello there." || got[1].Text != "Next" {
		t.Fatalf("got %q", texts(got))
	}
	got = Group([]Word{w(`said "end."`, 0, 0.3), w("More", 0.35, 0.6)})
	if len(got) != 2 {
		t.Fatalf("quote after period must break: %q", texts(got))
	}
	if got[0].Start != 0 || got[0].End != 0.3 || len(got[0].Words) != 1 {
		t.Fatalf("bounds: %+v", got[0])
	}
}

func TestGroupBreaksOnGap(t *testing.T) {
	got := Group([]Word{w("a", 0, 0.5), w("b", 0.6, 1.0), w("c", 1.7, 2.0)})
	if len(got) != 2 || got[0].Text != "a b" {
		t.Fatalf("gap 0.7 must break: %q", texts(got))
	}
	got = Group([]Word{w("a", 0, 0.5), w("b", 0.6, 1.0), w("c", 1.69, 2.0)})
	if len(got) != 1 {
		t.Fatalf("gap 0.69 must not break: %q", texts(got))
	}
}

func TestGroupMaxWordsAndSeconds(t *testing.T) {
	var ws []Word
	for i := 0; i < 25; i++ {
		ws = append(ws, w("x", float64(i)*0.2, float64(i)*0.2+0.2))
	}
	got := Group(ws)
	if len(got) != 2 || len(got[0].Words) != 20 || len(got[1].Words) != 5 {
		t.Fatalf("want 20+5 words, got %d sentences", len(got))
	}
	ws = nil
	for i := 0; i < 10; i++ {
		ws = append(ws, w("y", float64(i)*0.9, float64(i+1)*0.9))
	}
	got = Group(ws)
	if len(got) != 2 || len(got[0].Words) != 9 {
		t.Fatalf("want break once span >= 8s, got sizes %d", len(got[0].Words))
	}
}

func TestGroupMaxUsesItsOwnLimits(t *testing.T) {
	var ws []Word
	for i := 0; i < 25; i++ {
		ws = append(ws, w("x", float64(i)*0.2, float64(i)*0.2+0.2))
	}
	got := GroupMax(ws, 10, 4)
	if len(got) != 3 || len(got[0].Words) != 10 || len(got[2].Words) != 5 {
		t.Fatalf("want 10+10+5 words, got %d sentences", len(got))
	}
	ws = nil
	for i := 0; i < 6; i++ {
		ws = append(ws, w("y", float64(i)*0.9, float64(i+1)*0.9))
	}
	if got := GroupMax(ws, 10, 4); len(got) != 2 || len(got[0].Words) != 5 {
		t.Fatalf("want break once span >= 4s, got %d sentences", len(got))
	}
}

func TestBuildUsesHintsWhenPresent(t *testing.T) {
	hints := []Sentence{{Start: 0, End: 2.004, Text: " Hello world. "}, {Start: 2.004, End: 4, Text: "Bye now."}}
	words := []Word{w("Hello", 0, 0.8), w("world", 0.9, 1.6), w("Bye", 2.1, 2.5), w("now", 2.6, 3.0), w("late", 4.5, 4.8)}
	got := Build(words, hints, nil)
	if len(got) != 2 || got[0].Text != "Hello world." || got[0].End != 2.0 {
		t.Fatalf("got %+v", got)
	}
	if len(got[0].Words) != 2 || len(got[1].Words) != 3 {
		t.Fatalf("word attachment: %d, %d", len(got[0].Words), len(got[1].Words))
	}
}

func TestBuildKeepsHintWordsWhenNoFlatWords(t *testing.T) {
	hints := []Sentence{{Start: 0, End: 1, Text: "Hi there.", Words: []Word{w("Hi", 0, 0.5), w("there.", 0.5, 1)}}}
	got := Build(nil, hints, nil)
	if len(got) != 1 || len(got[0].Words) != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestBuildHintTextFallback(t *testing.T) {
	hints := []Sentence{{Start: 0, End: 1, Text: ""}}
	got := Build([]Word{w("Hi", 0, 0.4), w("you", 0.5, 0.9)}, hints, nil)
	if got[0].Text != "Hi you" {
		t.Fatalf("got %q", got[0].Text)
	}
}

func TestBuildWithoutHintsGroups(t *testing.T) {
	got := Build([]Word{w("One.", 0, 0.4), w("Two.", 0.5, 0.9)}, nil, nil)
	if len(got) != 2 {
		t.Fatalf("got %q", texts(got))
	}
	if got := Build(nil, nil, nil); got == nil || len(got) != 0 {
		t.Fatalf("empty input must give empty non-nil slice")
	}
}

func TestAssignSpeakers(t *testing.T) {
	turns := []SpeakerTurn{{Speaker: "speaker:0", Start: 0, End: 5}, {Speaker: "speaker:1", Start: 5, End: 9}}
	got := AssignSpeakers([]Word{w("a", 4.0, 4.5), w("b", 6, 7), w("c", 9.5, 9.8)}, turns)
	if got[0].Speaker != "S0" || got[1].Speaker != "S1" || got[2].Speaker != "" {
		t.Fatalf("got %+v", got)
	}
	ss := Build([]Word{w("a", 4.0, 4.5), w("b", 4.6, 5.6), w("c.", 5.7, 6.5)}, nil, turns)
	if ss[0].Speaker != "S1" {
		t.Fatalf("majority speaker: %+v", ss[0])
	}
}
