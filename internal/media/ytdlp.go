package media

import (
	"context"
	"errors"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/apperr"
)

// ytFormat prefers H.264 at <=1080p: AV1/VP9 4K decodes very slowly on 2 vCPU.
const ytFormat = "bv*[height<=1080][vcodec^=avc1]+ba[ext=m4a]/bv*[height<=1080]+ba/b[height<=1080]/b"

func downloadArgs(url, dst, cookies string) []string {
	args := []string{"--no-playlist", "-f", ytFormat, "--merge-output-format", "mp4"}
	if cookies != "" {
		args = append(args, "--cookies", cookies)
	}
	return append(args, "-o", dst, url)
}

func (r Runner) Download(ctx context.Context, url, dst, cookies string) error {
	_, stderr, err := r.exec(ctx, "", r.YtDlp, downloadArgs(url, dst, cookies))
	var ae *apperr.Error
	if errors.As(err, &ae) {
		ae.Message = "yt-dlp not found on PATH (needed for URL inputs)"
		return ae
	}
	if err == nil {
		return nil
	}
	e := apperr.New(apperr.Media, "yt-dlp failed: %s", apperr.Snippet([]byte(stderr)))
	e.Err = err
	if strings.Contains(stderr, "Sign in to confirm") || strings.Contains(stderr, "not a bot") {
		e.Hint = "YouTube blocked this server: pass --cookies <cookies.txt> (Netscape format) or give a local video file"
	} else {
		e.Retryable = true
	}
	return e
}
