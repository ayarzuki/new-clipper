package facecam

import (
	"context"
	"math"
	"os"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/media"
)

func streamer(x, y, size float64) Detection { return Detection{X: x, Y: y, Size: size, Q: 150} }

func TestLocateFindsStaticFace(t *testing.T) {
	// Streamer face bottom-right of a 1280x720 frame in 8 of 8 frames, plus
	// game characters that move around in some frames.
	frames := [][]Detection{
		{streamer(1116, 600, 114)},
		{streamer(1098, 598, 112), {X: 300, Y: 200, Size: 90, Q: 120}},
		{streamer(1138, 580, 108)},
		{streamer(1126, 594, 110), {X: 640, Y: 300, Size: 140, Q: 90}},
		{streamer(1140, 638, 116)},
		{streamer(1150, 594, 108)},
		{streamer(1120, 618, 114), {X: 900, Y: 150, Size: 60, Q: 40}},
		{streamer(1136, 622, 108)},
	}
	box, ok := Locate(frames, 1280, 720)
	if !ok {
		t.Fatal("static streamer face not found")
	}
	if box.X+box.W > 1280 || box.Y+box.H > 720 || box.X < 0 || box.Y < 0 {
		t.Fatalf("box outside frame: %+v", box)
	}
	if math.Abs(float64(box.W)/float64(box.H)-PanelAspect) > 0.02 {
		t.Fatalf("box aspect %.3f, want %.3f", float64(box.W)/float64(box.H), PanelAspect)
	}
	if !(box.X <= 1100 && box.X+box.W >= 1160 && box.Y <= 560 && box.Y+box.H >= 650) {
		t.Fatalf("box must contain the face with margin: %+v", box)
	}
	if box.X%2 != 0 || box.Y%2 != 0 || box.W%2 != 0 || box.H%2 != 0 {
		t.Fatalf("box must use even numbers for yuv420p: %+v", box)
	}
}

func TestLocateRejectsMovingOrRareFaces(t *testing.T) {
	moving := [][]Detection{
		{{X: 100, Y: 100, Size: 80, Q: 150}}, {{X: 400, Y: 300, Size: 80, Q: 150}}, {{X: 900, Y: 500, Size: 80, Q: 150}},
		{{X: 1100, Y: 200, Size: 80, Q: 150}}, {{X: 600, Y: 600, Size: 80, Q: 150}}, {},
	}
	if _, ok := Locate(moving, 1280, 720); ok {
		t.Fatal("a face that moves around is a game character, not a facecam")
	}
	rare := [][]Detection{{streamer(1116, 600, 114)}, {streamer(1116, 600, 114)}, {}, {}, {}, {}, {}, {}}
	if _, ok := Locate(rare, 1280, 720); ok {
		t.Fatal("a face in only 2 of 8 frames is not a facecam")
	}
	if _, ok := Locate([][]Detection{{streamer(10, 10, 20)}}, 1280, 720); ok {
		t.Fatal("too few frames")
	}
	weak := [][]Detection{{{X: 1116, Y: 600, Size: 114, Q: 4}}, {{X: 1116, Y: 600, Size: 114, Q: 4}}, {{X: 1116, Y: 600, Size: 114, Q: 4}}}
	if _, ok := Locate(weak, 1280, 720); ok {
		t.Fatal("low-quality detections must be ignored")
	}
}

func TestParseBox(t *testing.T) {
	cases := []struct {
		in   string
		want Box
	}{
		{"950,464,330,256", Box{X: 950, Y: 464, W: 330, H: 256}},
		{"0.75,0.5,0.25,0.5", Box{X: 960, Y: 360, W: 320, H: 360}},
		{" 951 , 465 , 331 , 257 ", Box{X: 950, Y: 464, W: 330, H: 256}},
	}
	for _, c := range cases {
		got, err := ParseBox(c.in, 1280, 720)
		if err != nil || got != c.want {
			t.Errorf("ParseBox(%q) = %+v %v, want %+v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "1,2,3", "a,b,c,d", "1200,600,200,200", "-1,0,10,10", "0,0,0,10"} {
		if _, err := ParseBox(bad, 1280, 720); apperr.As(err).Code != apperr.BadInput {
			t.Errorf("ParseBox(%q) must be bad_input, got %v", bad, err)
		}
	}
	if err := ValidSyntax("0.7,0.6,0.3,0.4"); err != nil {
		t.Fatal(err)
	}
	if err := ValidSyntax("x"); apperr.As(err).Code != apperr.BadInput {
		t.Fatal("syntax check must reject non-numbers")
	}
}

// TestDetectOnRealVideo runs the detector on a real stream recording when
// FACECAM_TEST_VIDEO is set (the facecam must be in the bottom-right quarter).
func TestDetectOnRealVideo(t *testing.T) {
	video := os.Getenv("FACECAM_TEST_VIDEO")
	if video == "" || testing.Short() {
		t.Skip("set FACECAM_TEST_VIDEO to run")
	}
	r := media.NewRunner(nil)
	info, err := r.Probe(context.Background(), video)
	if err != nil {
		t.Fatal(err)
	}
	box, ok, err := Detect(context.Background(), r, video, info.DurationS, info.Width, info.Height)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if box.X < info.Width/2 || box.Y < info.Height/2 {
		t.Fatalf("expected the bottom-right facecam, got %+v", box)
	}
	t.Logf("facecam %+v in %dx%d", box, info.Width, info.Height)
}
