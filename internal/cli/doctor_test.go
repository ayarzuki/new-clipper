package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ayarzuki/new-clipper/internal/testutil"
)

func checksByName(t *testing.T, m map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, c := range m["checks"].([]any) {
		cm := c.(map[string]any)
		out[cm["name"].(string)] = cm
	}
	return out
}

func TestDoctorOffline(t *testing.T) {
	testutil.RequireFFmpeg(t)
	code, m, _ := runMain(t, "doctor", "--offline")
	cs := checksByName(t, m)
	for _, n := range []string{"ffmpeg", "ffprobe", "libass", "libx264", "libopus"} {
		if cs[n] == nil || cs[n]["ok"] != true || cs[n]["required"] != true {
			t.Errorf("check %s: %v", n, cs[n])
		}
	}
	if code != 0 || m["ok"] != true {
		t.Fatalf("code=%d %v", code, m)
	}
	if _, ok := cs["net:api.fish.audio"]; ok {
		t.Fatal("--offline must skip network checks")
	}
}

func TestDoctorMissingFFmpeg(t *testing.T) {
	t.Setenv("PATH", "")
	code, m, _ := runMain(t, "doctor", "--offline")
	cs := checksByName(t, m)
	if code != 3 || m["ok"] != false || cs["ffmpeg"]["ok"] != false || cs["ffmpeg"]["required"] != true {
		t.Fatalf("code=%d %v", code, m)
	}
	if cs["yt-dlp"]["required"] != false {
		t.Fatal("yt-dlp is optional")
	}
}

func TestDoctorNeverPrintsKeys(t *testing.T) {
	t.Setenv("FISH_API_KEY", "secret-123")
	t.Setenv("GROQ_API_KEY", "")
	var out, errb bytes.Buffer
	Main([]string{"doctor", "--offline"}, &out, &errb)
	if strings.Contains(out.String()+errb.String(), "secret-123") {
		t.Fatal("key value leaked")
	}
	code, m, _ := runMain(t, "doctor", "--offline")
	cs := checksByName(t, m)
	if cs["key:FISH_API_KEY"]["detail"] != "set" || cs["key:GROQ_API_KEY"]["detail"] != "missing" || cs["key:FISH_API_KEY"]["required"] != false {
		t.Fatalf("code=%d %v", code, cs)
	}
}
