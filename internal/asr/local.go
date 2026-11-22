package asr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

// Local transcribes on this machine with Whisper (whisper.cpp), the no-key
// fallback. Backend "cli" runs whisper-cli (word-level timings); backend
// "ffmpeg" uses ffmpeg's built-in whisper filter (phrase-level timings,
// words spread across each phrase). An empty Backend is detected on use.
type Local struct {
	Backend, CLI, FFmpeg string
	// Model is a model name (e.g. "small-q5_1") or a path to a ggml .bin file.
	Model, ModelsDir, ModelsBaseURL string
	Threads                         int
	Nice                            bool
	Log                             io.Writer
}

func (Local) Name() string { return "local" }

// MaxChunkSeconds keeps each whisper run to 30 minutes of audio, which
// bounds memory and gives progress per chunk.
func (Local) MaxChunkSeconds() float64 { return 1800 }

var knownModels = map[string]bool{
	"tiny": true, "tiny-q5_1": true, "base": true, "base-q5_1": true, "small": true, "small-q5_1": true,
	"medium": true, "medium-q5_0": true, "large-v3": true, "large-v3-turbo": true, "large-v3-turbo-q5_0": true,
}

func (l Local) logf(format string, args ...any) {
	if l.Log != nil {
		fmt.Fprintf(l.Log, format+"\n", args...)
	}
}

// ResolveModel returns the model file path, downloading a named model into
// dir once (atomically) when it is missing.
func ResolveModel(ctx context.Context, model, dir, baseURL string, log io.Writer) (string, error) {
	if strings.HasSuffix(model, ".bin") || strings.ContainsAny(model, `/\`) {
		if _, err := os.Stat(model); err != nil {
			return "", apperr.New(apperr.Config, "Whisper model file not found: %s", model)
		}
		return model, nil
	}
	if !knownModels[model] {
		e := apperr.New(apperr.Config, "unknown Whisper model %q", model)
		e.Hint = "set WHISPER_MODEL to one of tiny, base, small, medium, large-v3-turbo (optionally -q5_1/-q5_0) or a .bin path"
		return "", e
	}
	path := filepath.Join(dir, "ggml-"+model+".bin")
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if log != nil {
		fmt.Fprintf(log, "    downloading Whisper model ggml-%s.bin (one time) into %s\n", model, dir)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/ggml-"+model+".bin", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e := apperr.New(apperr.Config, "download Whisper model: %v", err)
		e.Retryable = true
		return "", e
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", apperr.New(apperr.Config, "download Whisper model: HTTP %d", resp.StatusCode)
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	_, cerr := io.Copy(f, resp.Body)
	f.Close()
	if cerr != nil {
		os.Remove(tmp)
		e := apperr.New(apperr.Config, "download Whisper model: %v", cerr)
		e.Retryable = true
		return "", e
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// DetectBackend picks whisper-cli when available (word-level timings), else
// ffmpeg's whisper filter.
func DetectBackend(cli, ffmpeg string) (backend, cliPath string, err error) {
	if cli != "" {
		if p, err := exec.LookPath(cli); err == nil {
			return "cli", p, nil
		}
		return "", "", apperr.New(apperr.Config, "WHISPER_CLI not found: %s", cli)
	}
	if p, err := exec.LookPath("whisper-cli"); err == nil {
		return "cli", p, nil
	}
	if out, err := exec.Command(ffmpeg, "-hide_banner", "-filters").Output(); err == nil && bytes.Contains(out, []byte(" whisper ")) {
		return "ffmpeg", "", nil
	}
	e := apperr.New(apperr.Config, "no local Whisper available (no whisper-cli and ffmpeg lacks the whisper filter)")
	e.Hint = "run scripts/setup-vm.sh to install whisper-cli, or set FISH_API_KEY / GROQ_API_KEY to transcribe in the cloud"
	return "", "", e
}

func (l Local) run(ctx context.Context, bin string, args ...string) (string, error) {
	argv := append([]string{bin}, args...)
	if l.Nice && runtime.GOOS == "linux" {
		argv = append([]string{"nice", "-n", "10"}, argv...)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	msg := strings.TrimSpace(stderr.String())
	if len(msg) > 600 {
		msg = msg[len(msg)-600:]
	}
	return msg, err
}

func (l Local) Transcribe(ctx context.Context, audioPath, lang string) (Result, error) {
	backend, cli := l.Backend, l.CLI
	if backend == "" {
		var err error
		if backend, cli, err = DetectBackend(l.CLI, l.FFmpeg); err != nil {
			return Result{}, err
		}
	}
	model, err := ResolveModel(ctx, l.Model, l.ModelsDir, l.ModelsBaseURL, l.Log)
	if err != nil {
		return Result{}, err
	}
	if lang == "" {
		lang = "auto"
	}
	if backend == "cli" {
		return l.viaCLI(ctx, cli, model, audioPath, lang)
	}
	return l.viaFFmpeg(ctx, model, audioPath, lang)
}

func localErr(what, stderr string, err error) error {
	e := apperr.New(apperr.Media, "local Whisper %s failed: %v: %s", what, err, stderr)
	e.Provider, e.Err = "local", err
	return e
}

// filterValue quotes a value for an ffmpeg filter option (Windows drive
// colons and quotes included).
func filterValue(v string) string {
	v = strings.ReplaceAll(filepath.ToSlash(strings.ReplaceAll(v, `\`, "/")), ":", `\:`)
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func (l Local) viaFFmpeg(ctx context.Context, model, audioPath, lang string) (Result, error) {
	dest := audioPath + ".whisper.json"
	os.Remove(dest)
	// queue=20: a queue that fills Whisper's whole 30 s window returns only
	// the first phrase (measured on ffmpeg 8.1.1); 20 s keeps every phrase.
	af := fmt.Sprintf("whisper=model=%s:language=%s:queue=20:destination=%s:format=json", filterValue(model), lang, filterValue(dest))
	l.logf("    transcribing locally (ffmpeg whisper, %s)", filepath.Base(model))
	if msg, err := l.run(ctx, l.FFmpeg, "-hide_banner", "-nostdin", "-y", "-loglevel", "error", "-i", audioPath, "-af", af, "-f", "null", "-"); err != nil {
		return Result{}, localErr("(ffmpeg filter)", msg, err)
	}
	raw, err := os.ReadFile(dest)
	if err != nil {
		return Result{}, localErr("(ffmpeg filter)", "no output file", err)
	}
	segs, words, err := parseFFmpegWhisper(raw)
	if err != nil {
		return Result{}, localErr("(ffmpeg filter)", "unreadable output", err)
	}
	res := Result{Segments: segs, Words: words, Raw: raw}
	if lang != "auto" {
		res.Language = lang
	}
	if n := len(segs); n > 0 {
		res.AudioSeconds = segs[n-1].End
	}
	return res, nil
}

// parseFFmpegWhisper reads the filter's JSON lines ({"start","end" in ms,
// "text"}) and spreads each phrase's words over its span by length.
func parseFFmpegWhisper(raw []byte) ([]transcript.Sentence, []transcript.Word, error) {
	var segs []transcript.Sentence
	var words []transcript.Word
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var s struct {
			Start, End float64
			Text       string
		}
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			return nil, nil, err
		}
		text := strings.TrimSpace(s.Text)
		fields := strings.Fields(text)
		if len(fields) == 0 {
			continue
		}
		start, end := s.Start/1000, s.End/1000
		if end <= start {
			end = start + 0.3*float64(len(fields))
		}
		total := 0
		for _, f := range fields {
			total += utf8.RuneCountInString(f)
		}
		seg := transcript.Sentence{Start: start, End: end, Text: text}
		cum := 0
		for i, f := range fields {
			n := utf8.RuneCountInString(f)
			w := transcript.Word{Word: f, Start: round3(start + (end-start)*float64(cum)/float64(total))}
			cum += n
			w.End = round3(start + (end-start)*float64(cum)/float64(total))
			if i == len(fields)-1 {
				w.End = end
			}
			seg.Words = append(seg.Words, w)
		}
		segs = append(segs, seg)
		words = append(words, seg.Words...)
	}
	return segs, words, sc.Err()
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func (l Local) viaCLI(ctx context.Context, cli, model, audioPath, lang string) (Result, error) {
	wav := audioPath + ".16k.wav"
	defer os.Remove(wav)
	if msg, err := l.run(ctx, l.FFmpeg, "-hide_banner", "-nostdin", "-y", "-loglevel", "error", "-i", audioPath,
		"-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", wav); err != nil {
		return Result{}, localErr("(audio convert)", msg, err)
	}
	base := audioPath + ".whisper"
	threads := strconv.Itoa(max(1, l.Threads))
	l.logf("    transcribing locally (whisper-cli, %s)", filepath.Base(model))
	if msg, err := l.run(ctx, cli, "-m", model, "-f", wav, "-l", lang, "-t", threads, "-ml", "1", "-sow", "-oj", "-of", base, "-np"); err != nil {
		return Result{}, localErr("(whisper-cli)", msg, err)
	}
	raw, err := os.ReadFile(base + ".json")
	if err != nil {
		return Result{}, localErr("(whisper-cli)", "no output file", err)
	}
	words, detected, err := parseWhisperCLI(raw)
	if err != nil {
		return Result{}, localErr("(whisper-cli)", "unreadable output", err)
	}
	res := Result{Words: words, Language: detected, Raw: raw}
	if st, err := os.Stat(wav); err == nil {
		res.AudioSeconds = round3(float64(st.Size()-44) / 32000)
	}
	return res, nil
}

// parseWhisperCLI reads `whisper-cli -ml 1 -sow -oj` output: one entry per
// token; tokens without a leading space (punctuation) join the previous word.
func parseWhisperCLI(raw []byte) ([]transcript.Word, string, error) {
	var out struct {
		Result struct {
			Language string `json:"language"`
		} `json:"result"`
		Transcription []struct {
			Offsets struct {
				From, To int64
			} `json:"offsets"`
			Text string `json:"text"`
		} `json:"transcription"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, "", err
	}
	var words []transcript.Word
	for _, t := range out.Transcription {
		text := strings.TrimSpace(t.Text)
		if text == "" || strings.HasPrefix(text, "[_") {
			continue
		}
		from, to := float64(t.Offsets.From)/1000, float64(t.Offsets.To)/1000
		if !strings.HasPrefix(t.Text, " ") && len(words) > 0 {
			words[len(words)-1].Word += text
			words[len(words)-1].End = to
			continue
		}
		words = append(words, transcript.Word{Word: text, Start: from, End: to})
	}
	return words, out.Result.Language, nil
}
