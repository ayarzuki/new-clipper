package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

// Box is a rectangle in source-video pixels.
type Box struct{ X, Y, W, H int }

// CropExpr is a facecam crop whose position may change over time: X and Y
// are ffmpeg expressions of t (seconds since the clip start).
type CropExpr struct {
	W, H int
	X, Y string
}

// Split layout: gameplay on top, facecam below.
const (
	SplitTopH    = 1080
	SplitBottomH = 840
)

type RenderParams struct {
	Source              string
	SrcW, SrcH          int
	Facecam             *Box
	FacecamExpr         *CropExpr
	Start, End          float64
	ASSRel, FontsDirRel string
	Vertical, HasAudio  bool
	HookAudio           string
	HookWindow          float64
	Out                 string
	Dir                 string
}

func tmpPath(out string) string { return strings.TrimSuffix(out, ".mp4") + ".tmp.mp4" }

const (
	duckLevel = 0.2
	duckRamp  = 0.15
	voiceLag  = 150
)

// BuildRenderArgs builds the ffmpeg argv for one 1080x1920 clip. The ASS and
// fonts paths are relative to p.Dir so filter arguments never need escaping.
func BuildRenderArgs(p RenderParams, threads int) []string {
	args := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error", "-ss", num(p.Start), "-to", num(p.End), "-i", p.Source}
	if p.HookAudio != "" {
		args = append(args, "-i", p.HookAudio)
	}
	subs := "ass=" + p.ASSRel
	if p.FontsDirRel != "" {
		subs += ":fontsdir=" + p.FontsDirRel
	}
	var vf, video string
	split := (p.Facecam != nil || p.FacecamExpr != nil) && !p.Vertical && p.SrcW > 0 && p.SrcH > 0
	switch {
	case split:
		side := min(p.SrcW, p.SrcH) &^ 1
		face := ""
		if e := p.FacecamExpr; e != nil {
			face = fmt.Sprintf("crop=%d:%d:'%s':'%s'", e.W, e.H, e.X, e.Y)
		} else {
			face = fmt.Sprintf("crop=%d:%d:%d:%d", p.Facecam.W, p.Facecam.H, p.Facecam.X, p.Facecam.Y)
		}
		video = fmt.Sprintf("[0:v]split=2[gt][gf];[gt]crop=%d:%d:%d:%d,scale=1080:%d[top];"+
			"[gf]%s,scale=1080:%d[bot];[top][bot]vstack=inputs=2,fps=30,%s[v]",
			side, side, (p.SrcW-side)/2&^1, (p.SrcH-side)/2&^1, SplitTopH, face, SplitBottomH, subs)
	case p.Vertical:
		vf = "scale=1080:1920:force_original_aspect_ratio=decrease,pad=1080:1920:(ow-iw)/2:(oh-ih)/2,fps=30," + subs
	default:
		vf = "crop='trunc(min(iw,ih*9/16)/2)*2':ih:'(iw-min(iw,ih*9/16))/2':0,scale=1080:1920,fps=30," + subs
	}
	if !split {
		video = "[0:v]" + vf + "[v]"
	}
	switch {
	case p.HookAudio == "" && split:
		args = append(args, "-filter_complex", video, "-map", "[v]", "-map", "0:a:0?")
	case p.HookAudio == "":
		args = append(args, "-vf", vf, "-map", "0:v:0", "-map", "0:a:0?")
	default:
		var audio string
		if p.HasAudio {
			w, w1 := num(p.HookWindow), num(p.HookWindow-duckRamp)
			audio = fmt.Sprintf("[0:a]volume='if(lt(t,%s),%s,if(lt(t,%s),%s+%s*(t-%s)/%s,1))':eval=frame[bg];"+
				"[1:a]adelay=%d:all=1[vo];[bg][vo]amix=inputs=2:duration=first:dropout_transition=0:normalize=0[a]",
				w1, num(duckLevel), w, num(duckLevel), num(1-duckLevel), w1, num(duckRamp), voiceLag)
		} else {
			audio = fmt.Sprintf("[1:a]adelay=%d:all=1,apad[a]", voiceLag)
		}
		args = append(args, "-filter_complex", video+";"+audio, "-map", "[v]", "-map", "[a]")
		if !p.HasAudio {
			args = append(args, "-shortest")
		}
	}
	return append(args,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-threads", strconv.Itoa(max(1, threads)),
		"-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "128k", "-movflags", "+faststart", tmpPath(p.Out))
}

// Render encodes to a temp file and renames it, so a killed render never
// leaves a file that looks finished.
func (r Runner) Render(ctx context.Context, p RenderParams) error {
	tmp := tmpPath(p.Out)
	_, stderr, err := r.exec(ctx, p.Dir, r.FFmpeg, BuildRenderArgs(p, r.Threads))
	var ae *apperr.Error
	switch {
	case errors.As(err, &ae):
	case err != nil:
		err = mediaErr("ffmpeg", err, stderr)
	default:
		err = os.Rename(tmp, p.Out)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
