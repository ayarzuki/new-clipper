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

type RenderParams struct {
	Source              string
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
	var vf string
	if p.Vertical {
		vf = "scale=1080:1920:force_original_aspect_ratio=decrease,pad=1080:1920:(ow-iw)/2:(oh-ih)/2,fps=30," + subs
	} else {
		vf = "crop='trunc(min(iw,ih*9/16)/2)*2':ih:'(iw-min(iw,ih*9/16))/2':0,scale=1080:1920,fps=30," + subs
	}
	if p.HookAudio == "" {
		args = append(args, "-vf", vf, "-map", "0:v:0", "-map", "0:a:0?")
	} else {
		var audio string
		if p.HasAudio {
			w, w1 := num(p.HookWindow), num(p.HookWindow-duckRamp)
			audio = fmt.Sprintf("[0:a]volume='if(lt(t,%s),%s,if(lt(t,%s),%s+%s*(t-%s)/%s,1))':eval=frame[bg];"+
				"[1:a]adelay=%d:all=1[vo];[bg][vo]amix=inputs=2:duration=first:dropout_transition=0:normalize=0[a]",
				w1, num(duckLevel), w, num(duckLevel), num(1-duckLevel), w1, num(duckRamp), voiceLag)
		} else {
			audio = fmt.Sprintf("[1:a]adelay=%d:all=1,apad[a]", voiceLag)
		}
		args = append(args, "-filter_complex", "[0:v]"+vf+"[v];"+audio, "-map", "[v]", "-map", "[a]")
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
