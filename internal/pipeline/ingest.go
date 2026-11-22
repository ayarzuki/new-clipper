package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/timecode"
)

func IsURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// ingest never copies or re-encodes a local file: render decodes the
// original directly, which saves a full encode pass on 2 vCPU.
func ingest(ctx context.Context, j *job.Job, d Deps) error {
	o := j.Snapshot().Options
	var src string
	var err error
	switch {
	case o.Fake:
		src, _ = filepath.Abs(j.Path("source.mp4"))
		err = d.Media.SynthFakeSource(ctx, src, 150)
	case IsURL(o.Input):
		src, _ = filepath.Abs(j.Path("source.mp4"))
		err = d.Media.Download(ctx, o.Input, src, o.Cookies)
	default:
		src, _ = filepath.Abs(o.Input)
		if st, serr := os.Stat(src); serr != nil || st.IsDir() {
			return apperr.New(apperr.BadInput, "input file not found: %s", o.Input)
		}
	}
	if err != nil {
		return err
	}
	info, err := d.Media.Probe(ctx, src)
	if err != nil {
		return err
	}
	if info.VideoCodec == "" {
		return apperr.New(apperr.BadInput, "no video stream in %s", o.Input)
	}
	if info.HasAudio() {
		if err := d.Media.ExtractAudio(ctx, src, j.Path("audio.ogg")); err != nil {
			return err
		}
	}
	return j.Update(func(m *job.Manifest) {
		m.SourcePath, m.DurationS = src, timecode.Round2(info.DurationS)
		m.Vertical, m.HasAudio = info.Vertical(), info.HasAudio()
	})
}
