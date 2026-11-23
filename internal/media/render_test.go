package media

import (
	"slices"
	"strings"
	"testing"
)

func argAfter(args []string, flag string) string {
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

func base() RenderParams {
	return RenderParams{Source: "/abs/source.mp4", Start: 812.3, End: 856.9, ASSRel: "clips/01.ass", FontsDirRel: "../.fonts",
		HasAudio: true, Out: "/abs/clips/01_x.mp4", Dir: "/abs"}
}

func TestBuildRenderArgsLandscapeNoHook(t *testing.T) {
	a := BuildRenderArgs(base(), 2)
	iIn := slices.Index(a, "-i")
	if iSS := slices.Index(a, "-ss"); iSS < 0 || iSS > iIn || argAfter(a, "-ss") != "812.3" || argAfter(a, "-to") != "856.9" {
		t.Fatalf("seek args: %v", a)
	}
	want := "crop='trunc(min(iw,ih*9/16)/2)*2':ih:'(iw-min(iw,ih*9/16))/2':0,scale=1080:1920,fps=30,ass=clips/01.ass:fontsdir=../.fonts"
	if got := argAfter(a, "-vf"); got != want {
		t.Fatalf("vf:\n got %s\nwant %s", got, want)
	}
	for flag, val := range map[string]string{"-threads": "2", "-preset": "veryfast", "-crf": "21", "-movflags": "+faststart",
		"-c:v": "libx264", "-c:a": "aac", "-b:a": "128k", "-pix_fmt": "yuv420p", "-loglevel": "error"} {
		if argAfter(a, flag) != val {
			t.Errorf("%s = %q, want %q", flag, argAfter(a, flag), val)
		}
	}
	joined := strings.Join(a, " ")
	if !strings.Contains(joined, "-map 0:v:0 -map 0:a:0?") || !strings.HasSuffix(a[len(a)-1], "01_x.tmp.mp4") {
		t.Fatalf("maps/output: %v", a)
	}
	if slices.Contains(a, "-filter_complex") {
		t.Fatal("no hook must use -vf, not -filter_complex")
	}
}

func TestBuildRenderArgsVertical(t *testing.T) {
	p := base()
	p.Vertical = true
	if vf := argAfter(BuildRenderArgs(p, 2), "-vf"); !strings.HasPrefix(vf, "scale=1080:1920:force_original_aspect_ratio=decrease,pad=1080:1920:(ow-iw)/2:(oh-ih)/2,fps=30,ass=") {
		t.Fatalf("vf %s", vf)
	}
}

func TestBuildRenderArgsHookDucking(t *testing.T) {
	p := base()
	p.HookAudio, p.HookWindow = "/abs/clips/01_hook.mp3", 3.4
	a := BuildRenderArgs(p, 2)
	ins := []string{}
	for i, x := range a {
		if x == "-i" {
			ins = append(ins, a[i+1])
		}
	}
	if len(ins) != 2 || ins[1] != p.HookAudio {
		t.Fatalf("inputs %v", ins)
	}
	fc := argAfter(a, "-filter_complex")
	for _, want := range []string{
		"[0:v]crop=",
		"volume='if(lt(t,3.25),0.2,if(lt(t,3.4),0.2+0.8*(t-3.25)/0.15,1))':eval=frame",
		"adelay=150:all=1",
		"amix=inputs=2:duration=first:dropout_transition=0:normalize=0[a]",
	} {
		if !strings.Contains(fc, want) {
			t.Errorf("filter_complex missing %q:\n%s", want, fc)
		}
	}
	if j := strings.Join(a, " "); !strings.Contains(j, "-map [v] -map [a]") || slices.Contains(a, "-vf") {
		t.Fatalf("maps: %v", a)
	}
}

func TestBuildRenderArgsHookNoSourceAudio(t *testing.T) {
	p := base()
	p.HasAudio, p.HookAudio, p.HookWindow = false, "/abs/h.mp3", 3
	a := BuildRenderArgs(p, 2)
	fc := argAfter(a, "-filter_complex")
	if !strings.HasSuffix(fc, ";[1:a]adelay=150:all=1,apad[a]") || !slices.Contains(a, "-shortest") {
		t.Fatalf("%s / %v", fc, a)
	}
}

func TestBuildRenderArgsSplitFacecam(t *testing.T) {
	p := base()
	p.SrcW, p.SrcH = 1280, 720
	p.Facecam = &Box{X: 950, Y: 464, W: 330, H: 256}
	a := BuildRenderArgs(p, 2)
	fc := argAfter(a, "-filter_complex")
	for _, want := range []string{
		"[0:v]split=2[gt][gf]",
		"[gt]crop=720:720:280:0,scale=1080:1080[top]",
		"[gf]crop=330:256:950:464,scale=1080:840[bot]",
		"[top][bot]vstack=inputs=2,fps=30,ass=clips/01.ass:fontsdir=../.fonts[v]",
	} {
		if !strings.Contains(fc, want) {
			t.Errorf("filter_complex missing %q:\n%s", want, fc)
		}
	}
	if j := strings.Join(a, " "); !strings.Contains(j, "-map [v] -map 0:a:0?") || slices.Contains(a, "-vf") {
		t.Fatalf("split without hook must map [v] and the source audio: %v", a)
	}
	p.HookAudio, p.HookWindow = "/abs/h.mp3", 3
	fc = argAfter(BuildRenderArgs(p, 2), "-filter_complex")
	if !strings.Contains(fc, "[v];[0:a]volume=") || !strings.HasSuffix(fc, "[a]") {
		t.Fatalf("split with hook must add the ducking graph: %s", fc)
	}
	p.Vertical = true
	if fc := argAfter(BuildRenderArgs(p, 2), "-filter_complex"); strings.Contains(fc, "vstack") {
		t.Fatal("a vertical source never uses the split layout")
	}
}

func TestBuildRenderArgsTrackedFacecam(t *testing.T) {
	p := base()
	p.SrcW, p.SrcH = 1280, 720
	p.FacecamExpr = &CropExpr{W: 342, H: 266, X: "938+60.000*clip(t-5.000,0,1.000)", Y: "454"}
	fc := argAfter(BuildRenderArgs(p, 2), "-filter_complex")
	if !strings.Contains(fc, "[gf]crop=342:266:'938+60.000*clip(t-5.000,0,1.000)':'454',scale=1080:840[bot]") {
		t.Fatalf("tracked crop missing:\n%s", fc)
	}
	if !strings.Contains(fc, "vstack=inputs=2") {
		t.Fatal("tracked facecam uses the split layout")
	}
}
