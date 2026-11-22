package naming

import (
	"strings"
	"testing"
	"time"
)

func TestSlugify(t *testing.T) {
	if got := Slugify("The 3 rules of great data pipelines"); got != "the_3_rules_of_great_data_pipelines" {
		t.Errorf("got %q", got)
	}
	if got := Slugify("🔥!!"); got != "clip" {
		t.Errorf("got %q", got)
	}
	if got := Slugify(strings.Repeat("abc ", 20)); len(got) > 40 {
		t.Errorf("too long: %q", got)
	}
}

func TestJobID(t *testing.T) {
	now := time.Date(2026, 11, 22, 10, 15, 0, 0, time.Local)
	if got := JobID("fake:mytest", now); got != "fake-mytest-20261122-101500" {
		t.Errorf("got %q", got)
	}
	got := JobID("https://www.youtube.com/watch?v=abc", now)
	if !strings.HasPrefix(got, "https-www-youtube-com-wa-") {
		t.Errorf("got %q", got)
	}
	if got := JobID("!!!", now); got != "job-20261122-101500" {
		t.Errorf("got %q", got)
	}
}
