package pipeline

import (
	"context"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/asr"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

func asrStage(ctx context.Context, j *job.Job, d Deps) error {
	m := j.Snapshot()
	if !m.HasAudio {
		return apperr.New(apperr.NoSpeech, "source has no audio track")
	}
	res, err := asr.TranscribeChunked(ctx, d.ASR, j.Path("audio.ogg"), m.DurationS, m.Options.Lang, j.Dir, d.Media.CutAudio)
	if err != nil {
		return err
	}
	if err := writeJSON(j.Path("asr.json"), res); err != nil {
		return err
	}
	return j.Update(func(m *job.Manifest) {
		m.ASRProvider = d.ASR.Name()
		if !m.Options.Fake {
			m.Usage.ASRAudioS = res.AudioSeconds
		}
	})
}

func normalize(ctx context.Context, j *job.Job, d Deps) error {
	var res asr.Result
	if err := readJSON(j.Path("asr.json"), &res); err != nil {
		return err
	}
	return writeJSON(j.Path("transcript.json"), transcript.Build(res.Words, res.Segments, res.Turns))
}
