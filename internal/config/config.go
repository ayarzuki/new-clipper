package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	WorkDir, FishAPIKey, GroqAPIKey, DeepSeekAPIKey, FishVoiceID string
	FishTTSModel, FishASRModel, DeepSeekModel, YtdlpCookies      string
	Port                                                         int
	FishBaseURL, GroqBaseURL, DeepSeekBaseURL                    string
	// Local Whisper fallback, used when neither a Fish nor a Groq key is set.
	WhisperModel, ModelsDir, ModelsBaseURL, WhisperCLI string
}

// LoadDotEnv sets variables from KEY=VALUE files without overriding the real environment.
func LoadDotEnv(paths ...string) {
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.Trim(strings.Trim(strings.TrimSpace(v), `"`), `'`)
			if _, set := os.LookupEnv(k); k != "" && !set {
				os.Setenv(k, v)
			}
		}
		f.Close()
	}
}

// IsPlaceholder reports values copied from .env.example that are not real keys.
func IsPlaceholder(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v != "" && (strings.Contains(v, "replace_me") || v == "changeme" || strings.HasPrefix(v, "your_"))
}

// key reads a secret, treating placeholder values as unset.
func key(name string) string {
	if v := os.Getenv(name); !IsPlaceholder(v) {
		return v
	}
	return ""
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func FromEnv() Config {
	port, err := strconv.Atoi(os.Getenv("PORT"))
	if err != nil || port <= 0 {
		port = 8765
	}
	return Config{
		WorkDir:         env("CLIPPER_WORK_DIR", "work"),
		FishAPIKey:      key("FISH_API_KEY"),
		GroqAPIKey:      key("GROQ_API_KEY"),
		DeepSeekAPIKey:  key("DEEPSEEK_API_KEY"),
		FishVoiceID:     key("FISH_VOICE_ID"),
		FishTTSModel:    env("FISH_TTS_MODEL", "s2.1-pro"),
		FishASRModel:    env("FISH_ASR_MODEL", "transcribe-1-pro"),
		DeepSeekModel:   env("DEEPSEEK_MODEL", "deepseek-flash"),
		YtdlpCookies:    os.Getenv("YTDLP_COOKIES"),
		Port:            port,
		FishBaseURL:     "https://api.fish.audio",
		GroqBaseURL:     "https://api.groq.com",
		DeepSeekBaseURL: "https://api.deepseek.com",
		WhisperModel:    env("WHISPER_MODEL", "small-q5_1"),
		ModelsDir:       env("CLIPPER_MODELS_DIR", "models"),
		ModelsBaseURL:   "https://huggingface.co/ggerganov/whisper.cpp/resolve/main",
		WhisperCLI:      os.Getenv("WHISPER_CLI"),
	}
}
