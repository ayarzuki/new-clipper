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
		FishAPIKey:      os.Getenv("FISH_API_KEY"),
		GroqAPIKey:      os.Getenv("GROQ_API_KEY"),
		DeepSeekAPIKey:  os.Getenv("DEEPSEEK_API_KEY"),
		FishVoiceID:     os.Getenv("FISH_VOICE_ID"),
		FishTTSModel:    env("FISH_TTS_MODEL", "s2.1-pro"),
		FishASRModel:    env("FISH_ASR_MODEL", "transcribe-1-pro"),
		DeepSeekModel:   env("DEEPSEEK_MODEL", "deepseek-flash"),
		YtdlpCookies:    os.Getenv("YTDLP_COOKIES"),
		Port:            port,
		FishBaseURL:     "https://api.fish.audio",
		GroqBaseURL:     "https://api.groq.com",
		DeepSeekBaseURL: "https://api.deepseek.com",
	}
}
