package facecam

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/media"
)

func faceAt(x, y float64) []Detection { return []Detection{{X: x, Y: y, Size: 110, Q: 150}} }

func TestBuildTrackStaticFaceIsConstant(t *testing.T) {
	var frames [][]Detection
	for i := 0; i < 30; i++ {
		frames = append(frames, faceAt(1120+float64(i%3)*4, 600+float64(i%2)*3)) // small jitter
	}
	tr, ok := BuildTrack(frames, 1, 1280, 720)
	if !ok {
		t.Fatal("face not tracked")
	}
	if len(tr.Keys) != 1 {
		t.Fatalf("jitter inside the dead zone must not move the crop: %d keyframes", len(tr.Keys))
	}
	e := tr.Expr()
	if strings.Contains(e.X, "t") || strings.Contains(e.Y, "t") {
		t.Fatalf("a static crop needs constant expressions: %+v", e)
	}
}

func TestBuildTrackFollowsMovingFace(t *testing.T) {
	var frames [][]Detection
	for i := 0; i < 30; i++ {
		x := 900.0
		if i >= 15 {
			x = 1100 // the streamer leans right
		}
		frames = append(frames, faceAt(x, 560))
	}
	tr, ok := BuildTrack(frames, 1, 1280, 720)
	if !ok || len(tr.Keys) < 2 {
		t.Fatalf("ok=%v keys=%d", ok, len(tr.Keys))
	}
	first, last := tr.At(0), tr.At(29)
	if last.X <= first.X+100 {
		t.Fatalf("crop must follow the face to the right: %+v -> %+v", first, last)
	}
	for s := 0.0; s <= 29; s += 0.25 {
		p := tr.At(s)
		if p.X < 0 || p.Y < 0 || p.X+tr.W > 1280 || p.Y+tr.H > 720 {
			t.Fatalf("crop leaves the frame at t=%.2f: %+v", s, p)
		}
		if p2 := tr.At(s + 0.25); abs(p2.X-p.X) > 60 {
			t.Fatalf("crop jumps %d px in 0.25 s at t=%.2f; it must pan smoothly", p2.X-p.X, s)
		}
	}
	if e := tr.Expr(); !strings.Contains(e.X, "clip(t-") {
		t.Fatalf("moving crop must be a time expression: %s", e.X)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestBuildTrackHoldsWhenFaceBriefyMissing(t *testing.T) {
	var frames [][]Detection
	for i := 0; i < 20; i++ {
		if i >= 8 && i < 12 {
			frames = append(frames, nil) // streamer ducks out of frame
			continue
		}
		frames = append(frames, faceAt(1120, 600))
	}
	tr, ok := BuildTrack(frames, 1, 1280, 720)
	if !ok || len(tr.Keys) != 1 {
		t.Fatalf("missing seconds must hold the last position: ok=%v keys=%d", ok, len(tr.Keys))
	}
}

func TestBuildTrackNoFace(t *testing.T) {
	frames := make([][]Detection, 20)
	frames[3] = faceAt(1120, 600) // one stray detection is not a facecam
	if _, ok := BuildTrack(frames, 1, 1280, 720); ok {
		t.Fatal("a clip without a steady face must report no track")
	}
}

func TestTrackExprCropsCorrectlyInFFmpeg(t *testing.T) {
	if testing.Short() {
		t.Skip("needs ffmpeg")
	}
	if _, err := media.NewRunner(nil).Probe(context.Background(), os.DevNull); err != nil && strings.Contains(err.Error(), "not found on PATH") {
		t.Skip("needs ffmpeg")
	}
	var frames [][]Detection
	for i := 0; i < 10; i++ {
		x := 700.0
		if i >= 5 {
			x = 1000
		}
		frames = append(frames, faceAt(x, 500))
	}
	tr, ok := BuildTrack(frames, 1, 1280, 720)
	if !ok {
		t.Fatal("no track")
	}
	ctx := context.Background()
	r := media.NewRunner(nil)
	dir := t.TempDir()
	src := dir + "/src.mp4"
	if err := r.SynthFakeSource(ctx, src, 10); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(dir+"/c.ass", []byte("[Script Info]\nScriptType: v4.00+\n\n[Events]\n"), 0o644)
	e := tr.Expr()
	out := dir + "/out.mp4"
	err := r.Render(ctx, media.RenderParams{Source: src, SrcW: 1280, SrcH: 720, FacecamExpr: &e,
		Start: 0, End: 10, ASSRel: "c.ass", HasAudio: true, Out: out, Dir: dir})
	if err != nil {
		t.Fatalf("ffmpeg rejected the track expression: %v\n%s / %s", err, e.X, e.Y)
	}
	if info, _ := r.Probe(ctx, out); info.Width != 1080 || info.Height != 1920 {
		t.Fatalf("%+v", info)
	}
}

// TestTrackClipOnRealVideo tracks 30 s of a real stream (FACECAM_TEST_VIDEO).
func TestTrackClipOnRealVideo(t *testing.T) {
	video := os.Getenv("FACECAM_TEST_VIDEO")
	if video == "" || testing.Short() {
		t.Skip("set FACECAM_TEST_VIDEO to run")
	}
	r := media.NewRunner(nil)
	info, err := r.Probe(context.Background(), video)
	if err != nil {
		t.Fatal(err)
	}
	tr, ok, err := TrackClip(context.Background(), r, video, 600, 30, info.Width, info.Height)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	p := tr.At(15)
	if p.X < info.Width/2 || p.Y < info.Height/3 {
		t.Fatalf("expected the bottom-right facecam, got %+v", p)
	}
	t.Logf("track %dx%d, %d keyframes, x: %s", tr.W, tr.H, len(tr.Keys), tr.Expr().X)
}
