// Package timecode ports ai-clipper's timestamp helpers. Rounding follows
// Python's round() (half-even) so generated captions match the reference.
package timecode

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

func Parse(s string) float64 {
	v, _ := ParseStrict(s)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// ParseStrict is Parse that reports failure, including non-finite values.
func ParseStrict(s string) (float64, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	parts := strings.Split(s, ":")
	vals := make([]float64, len(parts))
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return 0, false
		}
		vals[i] = v
	}
	var out float64
	switch len(vals) {
	case 3:
		out = vals[0]*3600 + vals[1]*60 + vals[2]
	case 2:
		out = vals[0]*60 + vals[1]
	default:
		out = vals[0]
	}
	return out, !math.IsNaN(out) && !math.IsInf(out, 0)
}

func pyRound(x float64) int64 { return int64(math.RoundToEven(x)) }

func SRT(sec float64) string {
	ms := pyRound(sec * 1000)
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func ASS(sec float64) string {
	cs := pyRound(sec * 100)
	return fmt.Sprintf("%d:%02d:%02d.%02d", cs/360000, cs/6000%60, cs/100%60, cs%100)
}

func Clock(sec float64) string {
	ms := pyRound(sec * 1000)
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// Round2 matches Python's round(x, 2): correctly rounded on the exact binary value.
func Round2(x float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', 2, 64), 64)
	return v
}
