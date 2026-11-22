package media

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/testutil"
)

const tinyASS = "[Script Info]\nScriptType: v4.00+\nPlayResX: 1080\nPlayResY: 1920\n\n[V4+ Styles]\n" +
	"Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n" +
	"Style: Default,Liberation Sans,100,&H00FFFFFF,&H0000D7FF,&H00000000,&H80000000,-1,0,0,0,100,100,0,0,1,4,1,2,40,40,520,1\n\n" +
	"[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
	"Dialogue: 0,0:00:00.00,0:00:03.00,Default,,0,0,0,,Hello world\n"

func TestRunnerProbeAndRender(t *testing.T) {
	testutil.RequireFFmpeg(t)
	ctx := context.Background()
	dir := t.TempDir()
	var log bytes.Buffer
	r := NewRunner(&log)
	src := filepath.Join(dir, "source.mp4")
	if err := r.SynthFakeSource(ctx, src, 20); err != nil {
		t.Fatal(err)
	}
	info, err := r.Probe(ctx, src)
	if err != nil || info.Width != 1280 || info.Height != 720 || info.AudioCodec != "aac" || info.VideoCodec != "h264" ||
		info.DurationS < 19.9 || info.DurationS > 20.1 || info.Vertical() || !info.HasAudio() || info.FPS != 30 {
		t.Fatalf("probe %+v err %v", info, err)
	}
	if err := r.ExtractAudio(ctx, src, filepath.Join(dir, "audio.ogg")); err != nil {
		t.Fatal(err)
	}
	if err := r.CutAudio(ctx, filepath.Join(dir, "audio.ogg"), filepath.Join(dir, "cut.ogg"), 5, 4); err != nil {
		t.Fatal(err)
	}
	if a, _ := r.Probe(ctx, filepath.Join(dir, "cut.ogg")); a.AudioCodec != "opus" || a.DurationS < 3.9 || a.DurationS > 4.1 {
		t.Fatalf("cut %+v", a)
	}
	os.MkdirAll(filepath.Join(dir, "clips"), 0o755)
	os.WriteFile(filepath.Join(dir, "clips", "01.ass"), []byte(tinyASS), 0o644)
	hook := filepath.Join(dir, "clips", "01_hook.mp3")
	if err := r.SynthTone(ctx, hook, 2); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "clips", "01_test.mp4")
	p := RenderParams{Source: src, Start: 2, End: 8, ASSRel: "clips/01.ass", HasAudio: true,
		HookAudio: hook, HookWindow: 3, Out: out, Dir: dir}
	if err := r.Render(ctx, p); err != nil {
		t.Fatalf("render: %v\nlog: %s", err, log.String())
	}
	o, err := r.Probe(ctx, out)
	if err != nil || o.Width != 1080 || o.Height != 1920 || o.VideoCodec != "h264" || o.AudioCodec != "aac" || o.DurationS < 5.9 || o.DurationS > 6.1 {
		t.Fatalf("output %+v err %v", o, err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "clips", "*.tmp.mp4")); len(m) != 0 {
		t.Fatalf("tmp left: %v", m)
	}
	poster := filepath.Join(dir, "clips", "01_poster.jpg")
	if err := r.Poster(ctx, out, poster); err != nil {
		t.Fatal(err)
	}
	if pi, _ := r.Probe(ctx, poster); pi.Width != 1080 || pi.Height != 1920 {
		t.Fatalf("poster %+v", pi)
	}
}

func TestRenderFailureIsMediaError(t *testing.T) {
	testutil.RequireFFmpeg(t)
	dir := t.TempDir()
	r := NewRunner(nil)
	err := r.Render(context.Background(), RenderParams{Source: filepath.Join(dir, "missing.mp4"), Start: 0, End: 2,
		ASSRel: "x.ass", Out: filepath.Join(dir, "o.mp4"), Dir: dir})
	if e := apperr.As(err); e.Code != apperr.Media || !strings.Contains(e.Message, "ffmpeg") {
		t.Fatalf("%+v", e)
	}
	if _, serr := os.Stat(filepath.Join(dir, "o.tmp.mp4")); serr == nil {
		t.Fatal("tmp output left after failure")
	}
}

func TestMissingBinaryIsConfig(t *testing.T) {
	r := NewRunner(nil)
	r.FFprobe = "definitely-not-ffprobe"
	_, err := r.Probe(context.Background(), "x.mp4")
	if e := apperr.As(err); e.Code != apperr.Config || !strings.Contains(e.Message, "definitely-not-ffprobe") {
		t.Fatalf("%+v", e)
	}
}

func buildFakeYtdlp(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fakeytdlp")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, "./testdata/fakeytdlp")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake yt-dlp: %v\n%s", err, out)
	}
	return bin
}

func TestDownloadBotCheckError(t *testing.T) {
	r := NewRunner(nil)
	r.YtDlp = buildFakeYtdlp(t)
	err := r.Download(context.Background(), "https://youtube.com/watch?v=x", filepath.Join(t.TempDir(), "source.mp4"), "")
	if e := apperr.As(err); e.Code != apperr.Media || !strings.Contains(e.Hint, "--cookies") {
		t.Fatalf("%+v", e)
	}
}

func TestDownloadArgs(t *testing.T) {
	a := downloadArgs("https://y/x", "/w/source.mp4", "/c.txt")
	want := []string{"--no-playlist", "-f", "bv*[height<=1080][vcodec^=avc1]+ba[ext=m4a]/bv*[height<=1080]+ba/b[height<=1080]/b",
		"--merge-output-format", "mp4", "--cookies", "/c.txt", "-o", "/w/source.mp4", "https://y/x"}
	if strings.Join(a, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v", a)
	}
	if strings.Contains(strings.Join(downloadArgs("u", "d", ""), " "), "--cookies") {
		t.Fatal("no cookies flag when empty")
	}
}
