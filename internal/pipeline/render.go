package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/captions"
	"github.com/ayarzuki/new-clipper/internal/fonts"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/llm"
	"github.com/ayarzuki/new-clipper/internal/media"
	"github.com/ayarzuki/new-clipper/internal/naming"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

const (
	minHookWindow = 3.0
	hookTail      = 0.4
	// splitCaptionMarginV puts the caption on the seam between the
	// 1080 px gameplay panel and the facecam panel.
	splitCaptionMarginV = 780
)

func clipFile(c llm.Clip) string {
	return fmt.Sprintf("clips/%02d_%s.mp4", c.ID, naming.Slugify(c.Title))
}

// hookCacheKey ties a cached hook voice to the exact text, voice and model,
// so a re-selected clip never reuses another hook's audio.
func hookCacheKey(d Deps, hook string) string { return d.VoiceKey + "|" + hook }

// hookVoice returns the cached or freshly generated hook audio and its window.
func hookVoice(ctx context.Context, j *job.Job, d Deps, c llm.Clip) (string, float64, error) {
	if !d.HookVoice || strings.TrimSpace(c.Hook) == "" {
		return "", minHookWindow, nil
	}
	path, _ := filepath.Abs(j.Path(fmt.Sprintf("clips/%02d_hook.mp3", c.ID)))
	keyPath := j.Path(fmt.Sprintf("clips/%02d_hook.key", c.ID))
	key := hookCacheKey(d, c.Hook)
	cached, _ := os.ReadFile(keyPath)
	if st, err := os.Stat(path); err != nil || st.Size() == 0 || string(cached) != key {
		n, err := d.TTS.Synthesize(ctx, c.Hook, path)
		if err != nil {
			return "", 0, err
		}
		if err := os.WriteFile(keyPath, []byte(key), 0o644); err != nil {
			return "", 0, err
		}
		j.Update(func(m *job.Manifest) {
			if !m.Options.Fake {
				m.Usage.TTSBytes += n
			}
		})
	}
	info, err := d.Media.Probe(ctx, path)
	if err != nil {
		return "", 0, err
	}
	return path, max(minHookWindow, info.DurationS+hookTail), nil
}

func render(ctx context.Context, j *job.Job, d Deps) error {
	m := j.Snapshot()
	var clips []llm.Clip
	var sents []transcript.Sentence
	if err := readJSON(j.Path("segments.json"), &clips); err != nil {
		return err
	}
	if err := readJSON(j.Path("transcript.json"), &sents); err != nil {
		return err
	}
	if m.Layout == "" {
		// Jobs ingested before layouts existed: decide it now.
		info, err := d.Media.Probe(ctx, m.SourcePath)
		if err != nil {
			return err
		}
		layout, box, warn, err := resolveLayout(ctx, d, m.Options, m.SourcePath, info)
		if err != nil {
			return err
		}
		j.Update(func(mm *job.Manifest) {
			mm.Layout, mm.Facecam, mm.SrcW, mm.SrcH = layout, box, info.Width, info.Height
			if warn != "" {
				mm.Warnings = append(mm.Warnings, warn)
			}
		})
		m = j.Snapshot()
	}
	tpl := captions.Find(d.Templates, m.Options.Template)
	dir, _ := filepath.Abs(j.Dir)
	if err := fonts.Extract(filepath.Join(filepath.Dir(dir), ".fonts")); err != nil {
		return err
	}
	for i, c := range clips {
		j.Update(func(m *job.Manifest) { m.Progress = &job.Progress{Stage: "render", Done: i, Total: len(clips)} })
		logf(d, "    clip %d/%d: %s", i+1, len(clips), c.Title)
		hook, window, err := hookVoice(ctx, j, d, c)
		if err != nil {
			return err
		}
		assRel := fmt.Sprintf("clips/%02d.ass", c.ID)
		in := captions.ASSInput{Hook: c.Hook, ClipStart: c.StartS, ClipEnd: c.EndS, Sentences: sents,
			Template: tpl, HookWindow: window, FontMap: captions.MapFont, DropEmoji: true}
		if m.Facecam != nil {
			in.MarginV = splitCaptionMarginV
		}
		ass := captions.BuildASS(in)
		if err := os.WriteFile(j.Path(assRel), []byte(ass), 0o644); err != nil {
			return err
		}
		out := filepath.Join(dir, filepath.FromSlash(clipFile(c)))
		err = d.Media.Render(ctx, media.RenderParams{
			Source: m.SourcePath, SrcW: m.SrcW, SrcH: m.SrcH, Facecam: m.Facecam,
			Start: c.StartS, End: c.EndS, ASSRel: assRel, FontsDirRel: "../.fonts",
			Vertical: m.Vertical, HasAudio: m.HasAudio, HookAudio: hook, HookWindow: window, Out: out, Dir: dir,
		})
		if err != nil {
			return err
		}
		if err := d.Media.Poster(ctx, out, filepath.Join(dir, "clips", fmt.Sprintf("%02d_poster.jpg", c.ID))); err != nil {
			return err
		}
		srt := captions.BuildSRT(sents, c.StartS, c.EndS)
		if err := os.WriteFile(j.Path(fmt.Sprintf("clips/%02d.srt", c.ID)), []byte(srt), 0o644); err != nil {
			return err
		}
	}
	return j.Update(func(m *job.Manifest) {
		m.Progress = &job.Progress{Stage: "render", Done: len(clips), Total: len(clips)}
		m.HookVoice = d.HookVoice
	})
}
