package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnvDoesNotOverride(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(p, []byte("A=1\n#c\nB=\"two\"\n  \nC='3'\n"), 0o644)
	t.Setenv("A", "0")
	os.Unsetenv("B")
	os.Unsetenv("C")
	t.Cleanup(func() { os.Unsetenv("B"); os.Unsetenv("C") })
	LoadDotEnv(p, filepath.Join(t.TempDir(), "missing.env"))
	if os.Getenv("A") != "0" || os.Getenv("B") != "two" || os.Getenv("C") != "3" {
		t.Fatalf("A=%q B=%q C=%q", os.Getenv("A"), os.Getenv("B"), os.Getenv("C"))
	}
}

func TestFromEnvDefaults(t *testing.T) {
	for _, k := range []string{"CLIPPER_WORK_DIR", "FISH_TTS_MODEL", "FISH_ASR_MODEL", "DEEPSEEK_MODEL", "PORT"} {
		t.Setenv(k, "")
	}
	c := FromEnv()
	if c.WorkDir != "work" || c.FishTTSModel != "s2.1-pro" || c.FishASRModel != "transcribe-1-pro" ||
		c.DeepSeekModel != "deepseek-flash" || c.Port != 8765 {
		t.Fatalf("defaults: %+v", c)
	}
	if c.FishBaseURL != "https://api.fish.audio" || c.GroqBaseURL != "https://api.groq.com" || c.DeepSeekBaseURL != "https://api.deepseek.com" {
		t.Fatalf("base urls: %+v", c)
	}
}

func TestFromEnvOverrides(t *testing.T) {
	t.Setenv("PORT", "9000")
	t.Setenv("FISH_API_KEY", "k")
	c := FromEnv()
	if c.Port != 9000 || c.FishAPIKey != "k" {
		t.Fatalf("%+v", c)
	}
}
