package cli

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/asr"
	"github.com/ayarzuki/new-clipper/internal/config"
)

type check struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Required bool   `json:"required"`
	Detail   string `json:"detail"`
}

func firstLine(b []byte) string {
	s, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(s)
}

func output(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

func binCheck(name string, required bool, versionArgs ...string) check {
	c := check{Name: name, Required: required}
	if _, err := exec.LookPath(name); err != nil {
		c.Detail = "not found on PATH"
		return c
	}
	out, err := output(name, versionArgs...)
	c.OK, c.Detail = err == nil, firstLine(out)
	return c
}

var (
	assFilter = regexp.MustCompile(`(?m)^\s*\S*\s+ass\s`)
)

// ffmpegFeatures checks the filters/encoders the render path needs.
func ffmpegFeatures(ffmpegOK bool) []check {
	type feature struct {
		name, list string
		re         *regexp.Regexp
		required   bool
	}
	features := []feature{
		{"libass", "-filters", assFilter, true},
		{"libx264", "-encoders", regexp.MustCompile(`\slibx264\s`), true},
		{"libopus", "-encoders", regexp.MustCompile(`\slibopus\s`), true},
		{"libmp3lame", "-encoders", regexp.MustCompile(`\slibmp3lame\s`), false},
	}
	lists := map[string]string{}
	var out []check
	for _, f := range features {
		c := check{Name: f.name, Required: f.required, Detail: "ffmpeg missing"}
		if ffmpegOK {
			if _, ok := lists[f.list]; !ok {
				b, _ := output("ffmpeg", "-hide_banner", f.list)
				lists[f.list] = string(b)
			}
			c.OK = f.re.MatchString(lists[f.list])
			c.Detail = map[bool]string{true: "available", false: "not built into this ffmpeg"}[c.OK]
		}
		out = append(out, c)
	}
	return out
}

func netCheck(host string) check {
	c := check{Name: "net:" + host}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("https://" + host + "/")
	if err != nil {
		c.Detail = apperr.Snippet([]byte(err.Error()))
		return c
	}
	resp.Body.Close()
	c.OK, c.Detail = true, "reachable (HTTP "+resp.Status+")"
	return c
}

func cmdDoctor(e env, args []string) int {
	fs := newFlags("doctor")
	offline := fs.Bool("offline", false, "skip network checks")
	if _, err := ParseInterspersed(fs, args); err != nil {
		return e.fail("", err)
	}
	ff := binCheck("ffmpeg", true, "-version")
	checks := []check{ff, binCheck("ffprobe", true, "-version")}
	checks = append(checks, ffmpegFeatures(ff.OK)...)
	checks = append(checks, binCheck("yt-dlp", false, "--version"))
	if runtime.GOOS == "linux" {
		c := check{Name: "nice", Detail: "ffmpeg runs at normal priority"}
		if _, err := exec.LookPath("nice"); err == nil {
			c.OK, c.Detail = true, "ffmpeg runs at nice 10"
		}
		checks = append(checks, c)
	}
	for _, k := range []string{"FISH_API_KEY", "GROQ_API_KEY", "DEEPSEEK_API_KEY", "FISH_VOICE_ID"} {
		v := os.Getenv(k)
		c := check{Name: "key:" + k, OK: v != "" && !config.IsPlaceholder(v), Detail: "missing"}
		switch {
		case c.OK:
			c.Detail = "set"
		case v != "":
			c.Detail = "placeholder value from .env.example, not a real key"
		}
		checks = append(checks, c)
	}
	lw := check{Name: "local-whisper", Detail: "used when no FISH_API_KEY/GROQ_API_KEY is set"}
	if backend, cli, err := asr.DetectBackend(e.cfg.WhisperCLI, "ffmpeg"); err == nil {
		lw.OK = true
		lw.Detail = map[string]string{"cli": "whisper-cli at " + cli, "ffmpeg": "ffmpeg whisper filter"}[backend] + ", model " + e.cfg.WhisperModel
	} else {
		lw.Detail = apperr.As(err).Message
	}
	checks = append(checks, lw)
	if !*offline {
		for _, h := range []string{"api.fish.audio", "api.groq.com", "api.deepseek.com"} {
			checks = append(checks, netCheck(h))
		}
	}
	ok := true
	for _, c := range checks {
		if c.Required && !c.OK {
			ok = false
		}
	}
	e.emit(map[string]any{"ok": ok, "checks": checks})
	if !ok {
		return apperr.ExitCode(apperr.New(apperr.Config, "required tools missing"))
	}
	return 0
}
