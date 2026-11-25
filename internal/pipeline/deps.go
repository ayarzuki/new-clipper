// Package pipeline runs a job's six stages (ingest, asr, normalize, select,
// render, package), skipping stages the manifest already marks done.
package pipeline

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/asr"
	"github.com/ayarzuki/new-clipper/internal/captions"
	"github.com/ayarzuki/new-clipper/internal/config"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/media"
	"github.com/ayarzuki/new-clipper/internal/transcript"
	"github.com/ayarzuki/new-clipper/internal/tts"
	"github.com/ayarzuki/new-clipper/internal/web"
)

type Selector interface {
	Select(ctx context.Context, s []transcript.Sentence, o llm.SelectOptions) ([]llm.RawClip, llm.Usage, error)
}

type Synth interface {
	Synthesize(ctx context.Context, text, dst string) (int, error)
}

type Deps struct {
	Media media.Runner
	ASR   asr.Provider
	// Retime, when set, transcribes each clip again for word-timed captions.
	Retime asr.Provider
	LLM    Selector
	// Speech, when set, keeps game and video voices out of a stream's captions.
	Speech    SpeechLabeler
	TTS       Synth
	HookVoice bool
	// VoiceKey identifies the voice and model; it keys the hook audio cache.
	VoiceKey  string
	Templates []captions.Template
	Log       io.Writer
	Now       func() time.Time
}

// toneSynth stands in for the hook voice in fake mode with a 2 s tone.
type toneSynth struct{ r media.Runner }

func (t toneSynth) Synthesize(ctx context.Context, _ string, dst string) (int, error) {
	return 0, t.r.SynthTone(ctx, dst, 2.0)
}

func missingKey(key, why string) error {
	e := apperr.New(apperr.Config, "%s is not set (needed for %s)", key, why)
	e.Hint = "add " + key + " to .env or the environment"
	return e
}

func ResolveHookVoice(opts job.Options, cfg config.Config) (bool, string, error) {
	switch opts.HookVoice {
	case "off":
		return false, "", nil
	case "on":
		if !opts.Fake && cfg.FishAPIKey == "" {
			return false, "", missingKey("FISH_API_KEY", "--hook-voice on")
		}
		return true, "", nil
	case "auto", "":
		if opts.Fake || cfg.FishAPIKey != "" {
			return true, "", nil
		}
		return false, "hook voice off: FISH_API_KEY not set", nil
	default:
		return false, "", apperr.New(apperr.BadInput, "--hook-voice must be auto, on or off (got %q)", opts.HookVoice)
	}
}

// NewDeps wires providers for a job and fails fast on a missing key.
func NewDeps(cfg config.Config, opts job.Options, log io.Writer) (Deps, []string, error) {
	if log == nil {
		log = io.Discard
	}
	tpls, err := captions.LoadTemplates(web.TemplatesJSON)
	if err != nil {
		return Deps{}, nil, apperr.New(apperr.Internal, "caption templates: %v", err)
	}
	d := Deps{Media: media.NewRunner(log), Templates: tpls, Log: log, Now: time.Now}
	var warnings []string
	hook, warn, err := ResolveHookVoice(opts, cfg)
	if err != nil {
		return Deps{}, nil, err
	}
	if warn != "" {
		warnings = append(warnings, warn)
	}
	d.HookVoice = hook
	if opts.Fake {
		d.ASR, d.TTS, d.VoiceKey = asr.Fake{}, toneSynth{d.Media}, "fake-tone"
		return d, warnings, nil
	}
	provider := opts.ASR
	if provider == "auto" || provider == "" {
		switch {
		case cfg.FishAPIKey != "":
			provider = "fish"
		case cfg.GroqAPIKey != "":
			provider = "groq"
		default:
			provider = "local"
			warnings = append(warnings, fmt.Sprintf("no FISH_API_KEY or GROQ_API_KEY: transcribing locally with Whisper (%s), slower and CPU-heavy", cfg.WhisperModel))
		}
	}
	switch provider {
	case "local":
		d.ASR = asr.Local{CLI: cfg.WhisperCLI, FFmpeg: d.Media.FFmpeg, Model: cfg.WhisperModel, ModelsDir: cfg.ModelsDir,
			ModelsBaseURL: cfg.ModelsBaseURL, Threads: d.Media.Threads, Nice: d.Media.Nice, Log: log}
		// Local Whisper times phrases, not words: with a cloud key, each
		// clip (about 45 s) is transcribed again so captions follow the voice.
		switch {
		case cfg.FishAPIKey != "":
			d.Retime = asr.Fish{APIKey: cfg.FishAPIKey, Model: cfg.FishASRModel, BaseURL: cfg.FishBaseURL}
		case cfg.GroqAPIKey != "":
			d.Retime = asr.Groq{APIKey: cfg.GroqAPIKey, BaseURL: cfg.GroqBaseURL}
		}
	case "fish":
		if cfg.FishAPIKey == "" {
			return Deps{}, nil, missingKey("FISH_API_KEY", "--asr fish")
		}
		d.ASR = asr.Fish{APIKey: cfg.FishAPIKey, Model: cfg.FishASRModel, BaseURL: cfg.FishBaseURL}
	case "groq":
		if cfg.GroqAPIKey == "" {
			return Deps{}, nil, missingKey("GROQ_API_KEY", "--asr groq")
		}
		d.ASR = asr.Groq{APIKey: cfg.GroqAPIKey, BaseURL: cfg.GroqBaseURL}
	default:
		return Deps{}, nil, apperr.New(apperr.BadInput, "--asr must be auto, fish, groq or local (got %q)", opts.ASR)
	}
	if cfg.DeepSeekAPIKey == "" {
		return Deps{}, nil, missingKey("DEEPSEEK_API_KEY", "clip selection")
	}
	ds := llm.DeepSeek{APIKey: cfg.DeepSeekAPIKey, Model: cfg.DeepSeekModel, BaseURL: cfg.DeepSeekBaseURL}
	d.LLM, d.Speech = ds, ds
	if hook {
		voice := opts.VoiceID
		if voice == "" {
			voice = cfg.FishVoiceID
		}
		d.TTS = tts.Fish{APIKey: cfg.FishAPIKey, Model: cfg.FishTTSModel, BaseURL: cfg.FishBaseURL, VoiceID: voice}
		d.VoiceKey = cfg.FishTTSModel + "|" + voice
	}
	return d, warnings, nil
}
