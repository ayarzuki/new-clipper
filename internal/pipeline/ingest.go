package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/facecam"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/media"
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
	layout, box, warn, err := resolveLayout(ctx, d, o, src, info)
	if err != nil {
		return err
	}
	if box != nil {
		logf(d, "    layout: split (facecam %d,%d %dx%d)", box.X, box.Y, box.W, box.H)
	} else {
		logf(d, "    layout: %s", layout)
	}
	return j.Update(func(m *job.Manifest) {
		m.SourcePath, m.DurationS = src, timecode.Round2(info.DurationS)
		m.Vertical, m.HasAudio = info.Vertical(), info.HasAudio()
		m.Layout, m.Facecam, m.SrcW, m.SrcH = layout, box, info.Width, info.Height
		if warn != "" {
			m.Warnings = append(m.Warnings, warn)
		}
	})
}

// resolveLayout decides between the split layout (gameplay on top, facecam
// below) and the center crop. A manual --facecam wins; otherwise a static
// face is searched for (skipped for fake sources, which have none).
func resolveLayout(ctx context.Context, d Deps, o job.Options, src string, info media.ProbeInfo) (string, *media.Box, string, error) {
	if o.Layout == "center" || info.Vertical() {
		return "center", nil, "", nil
	}
	if o.Facecam != "" {
		b, err := facecam.ParseBox(o.Facecam, info.Width, info.Height)
		if err != nil {
			return "", nil, "", err
		}
		return "split", &b, "", nil
	}
	if !o.Fake {
		b, ok, err := facecam.Detect(ctx, d.Media, src, info.DurationS, info.Width, info.Height)
		if err != nil {
			return "", nil, "", err
		}
		if ok {
			return "split", &b, "", nil
		}
	}
	if o.Layout == "split" {
		return "center", nil, "split layout requested but no facecam found; using the center crop (pass --facecam x,y,w,h)", nil
	}
	return "center", nil, "", nil
}
