package timecode

import "testing"

func TestParse(t *testing.T) {
	cases := map[string]float64{"00:01:25.000": 85, "01:05.5": 65.5, "12,5": 12.5, "bad": 0, "1:00:00": 3600}
	for in, want := range cases {
		if got := Parse(in); got != want {
			t.Errorf("Parse(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestFormats(t *testing.T) {
	if got := SRT(3661.5); got != "01:01:01,500" {
		t.Errorf("SRT = %q", got)
	}
	if got := ASS(85.004); got != "0:01:25.00" {
		t.Errorf("ASS = %q", got)
	}
	if got := Clock(85); got != "00:01:25.000" {
		t.Errorf("Clock = %q", got)
	}
	if got := ASS(0.125); got != "0:00:00.12" {
		t.Errorf("ASS half-even = %q", got)
	}
	if got := Round2(1.005); got != 1.0 { // 1.005 is 1.00499999... in binary, Python round gives 1.0
		t.Errorf("Round2 = %v", got)
	}
	if got := Round2(2.675); got != 2.67 {
		t.Errorf("Round2 = %v", got)
	}
}
