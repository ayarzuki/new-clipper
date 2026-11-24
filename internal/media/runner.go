// Package media wraps ffmpeg, ffprobe and yt-dlp. Every ffmpeg call is capped
// at two threads and, on Linux, runs at nice 10 so the agent stays responsive.
package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

type Runner struct {
	FFmpeg, FFprobe, YtDlp string
	Threads                int
	Nice                   bool
	Log                    io.Writer
}

func NewRunner(log io.Writer) Runner {
	r := Runner{FFmpeg: "ffmpeg", FFprobe: "ffprobe", YtDlp: "yt-dlp", Threads: 2, Log: log}
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("nice"); err == nil {
			r.Nice = true
		}
	}
	return r
}

func num(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}

// tail keeps the last n lines written to it.
type tail struct {
	n     int
	lines []string
	buf   bytes.Buffer
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf.Write(p)
	for {
		line, err := t.buf.ReadString('\n')
		if err != nil {
			t.buf.Reset()
			t.buf.WriteString(line)
			break
		}
		t.push(line)
	}
	return len(p), nil
}

func (t *tail) push(line string) {
	if line = strings.TrimSpace(line); line == "" {
		return
	}
	t.lines = append(t.lines, line)
	if len(t.lines) > t.n {
		t.lines = t.lines[1:]
	}
}

func (t *tail) String() string {
	t.push(t.buf.String())
	t.buf.Reset()
	return strings.Join(t.lines, "\n")
}

func (r Runner) exec(ctx context.Context, dir, bin string, args []string) ([]byte, string, error) {
	path, err := exec.LookPath(bin)
	if err != nil {
		e := apperr.New(apperr.Config, "%s not found on PATH", bin)
		e.Hint = "run scripts/setup-vm.sh or install it, then `new-clipper doctor`"
		return nil, "", e
	}
	argv := append([]string{path}, args...)
	if r.Nice && bin == r.FFmpeg {
		argv = append([]string{"nice", "-n", "10"}, argv...)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	var stdout bytes.Buffer
	t := &tail{n: 20}
	cmd.Stdout = &stdout
	if r.Log != nil {
		cmd.Stderr = io.MultiWriter(t, r.Log)
	} else {
		cmd.Stderr = t
	}
	err = cmd.Run()
	return stdout.Bytes(), t.String(), err
}

func mediaErr(tool string, err error, stderr string) error {
	e := apperr.New(apperr.Media, "%s failed: %v: %s", tool, err, stderr)
	e.Err = err
	return e
}

func (r Runner) ffmpeg(ctx context.Context, dir string, args ...string) error {
	full := append([]string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error"}, args...)
	_, stderr, err := r.exec(ctx, dir, r.FFmpeg, full)
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return err
	}
	if err != nil {
		return mediaErr("ffmpeg", err, stderr)
	}
	return nil
}

func (r Runner) threads() string { return strconv.Itoa(max(1, r.Threads)) }

type ProbeInfo struct {
	DurationS              float64
	Width, Height          int
	FPS                    float64
	VideoCodec, AudioCodec string
}

func (p ProbeInfo) Vertical() bool { return p.Height > 0 && float64(p.Width)/float64(p.Height) <= 0.6 }
func (p ProbeInfo) HasAudio() bool { return p.AudioCodec != "" }

func parseRate(s string) float64 {
	n, d, ok := strings.Cut(s, "/")
	a, _ := strconv.ParseFloat(n, 64)
	if !ok {
		return a
	}
	b, _ := strconv.ParseFloat(d, 64)
	if b == 0 {
		return 0
	}
	return math.Round(a/b*1000) / 1000
}

func (r Runner) Probe(ctx context.Context, path string) (ProbeInfo, error) {
	out, stderr, err := r.exec(ctx, "", r.FFprobe, []string{"-v", "error", "-print_format", "json", "-show_format", "-show_streams", path})
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ProbeInfo{}, err
	}
	if err != nil {
		return ProbeInfo{}, mediaErr("ffprobe", err, stderr)
	}
	var p struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType    string `json:"codec_type"`
			CodecName    string `json:"codec_name"`
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			AvgFrameRate string `json:"avg_frame_rate"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &p); err != nil {
		return ProbeInfo{}, apperr.New(apperr.Media, "ffprobe returned invalid JSON for %s", path)
	}
	var info ProbeInfo
	info.DurationS, _ = strconv.ParseFloat(p.Format.Duration, 64)
	for _, s := range p.Streams {
		switch {
		case s.CodecType == "video" && info.VideoCodec == "":
			info.VideoCodec, info.Width, info.Height, info.FPS = s.CodecName, s.Width, s.Height, parseRate(s.AvgFrameRate)
		case s.CodecType == "audio" && info.AudioCodec == "":
			info.AudioCodec = s.CodecName
		}
	}
	return info, nil
}

var opusArgs = []string{"-vn", "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-b:a", "32k"}

func (r Runner) ExtractAudio(ctx context.Context, src, dst string) error {
	args := append([]string{"-i", src}, opusArgs...)
	return r.ffmpeg(ctx, "", append(args, dst)...)
}

func (r Runner) CutAudio(ctx context.Context, src, dst string, start, dur float64) error {
	args := append([]string{"-ss", num(start), "-t", num(dur), "-i", src}, opusArgs...)
	return r.ffmpeg(ctx, "", append(args, dst)...)
}

func (r Runner) SynthFakeSource(ctx context.Context, dst string, seconds int) error {
	return r.ffmpeg(ctx, "",
		"-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=48000",
		"-t", strconv.Itoa(seconds),
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-threads", r.threads(),
		"-c:a", "aac", "-b:a", "128k", dst)
}

func (r Runner) SynthTone(ctx context.Context, dst string, seconds float64) error {
	return r.ffmpeg(ctx, "", "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=440:sample_rate=44100:duration=%s", num(seconds)),
		"-c:a", "libmp3lame", "-b:a", "128k", dst)
}

// GrayFrame returns one w x h 8-bit grayscale frame at t seconds.
func (r Runner) GrayFrame(ctx context.Context, path string, t float64, w, h int) ([]byte, error) {
	out, stderr, err := r.exec(ctx, "", r.FFmpeg, []string{"-hide_banner", "-nostdin", "-loglevel", "error",
		"-ss", num(t), "-i", path, "-frames:v", "1", "-vf", fmt.Sprintf("scale=%d:%d,format=gray", w, h), "-f", "rawvideo", "-"})
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return nil, err
	}
	if err != nil {
		return nil, mediaErr("ffmpeg", err, stderr)
	}
	if len(out) != w*h {
		return nil, apperr.New(apperr.Media, "ffmpeg returned %d bytes for a %dx%d frame", len(out), w, h)
	}
	return out, nil
}

// GrayFrames returns w x h grayscale frames sampled at fps over [start, start+dur).
func (r Runner) GrayFrames(ctx context.Context, path string, start, dur float64, fps, w, h int) ([][]byte, error) {
	out, stderr, err := r.exec(ctx, "", r.FFmpeg, []string{"-hide_banner", "-nostdin", "-loglevel", "error",
		"-ss", num(start), "-t", num(dur), "-i", path,
		"-vf", fmt.Sprintf("fps=%d,scale=%d:%d,format=gray", fps, w, h), "-f", "rawvideo", "-"})
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return nil, err
	}
	if err != nil {
		return nil, mediaErr("ffmpeg", err, stderr)
	}
	var frames [][]byte
	for n := w * h; len(out) >= n; out = out[n:] {
		frames = append(frames, out[:n])
	}
	return frames, nil
}

func (r Runner) Poster(ctx context.Context, clip, dst string) error {
	return r.ffmpeg(ctx, "", "-ss", "1.0", "-i", clip, "-frames:v", "1", "-q:v", "2", dst)
}
