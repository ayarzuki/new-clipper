package naming

import (
	"regexp"
	"strings"
	"time"
)

var nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]+`)

func Slugify(title string) string {
	s := strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(title), "_"), "_")
	if len(s) > 40 {
		s = s[:40]
	}
	if s == "" {
		return "clip"
	}
	return s
}

func JobID(input string, now time.Time) string {
	s := strings.ToLower(strings.Trim(nonAlnum.ReplaceAllString(strings.TrimSpace(input), "-"), "-"))
	if len(s) > 24 {
		s = s[:24]
	}
	s = strings.Trim(s, "-")
	if s == "" {
		s = "job"
	}
	return s + "-" + now.Format("20060102-150405")
}
