package asr

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

type Splitter func(ctx context.Context, src, dst string, start, dur float64) error

const overlap = 3.0

// MergeChunks shifts each chunk by its offset and keeps only items starting
// inside [offset_i, offset_{i+1}), which drops the duplicated overlap.
func MergeChunks(parts []Result, offsets []float64) Result {
	var out Result
	for i, p := range parts {
		off, upper := offsets[i], math.Inf(1)
		if i+1 < len(offsets) {
			upper = offsets[i+1]
		}
		in := func(start float64) bool { return start >= 0 && start+off < upper }
		shift := func(ws []transcript.Word) []transcript.Word {
			out := make([]transcript.Word, len(ws))
			for k, w := range ws {
				w.Start += off
				w.End += off
				out[k] = w
			}
			return out
		}
		for _, w := range p.Words {
			if in(w.Start) {
				out.Words = append(out.Words, shift([]transcript.Word{w})...)
			}
		}
		for _, s := range p.Segments {
			if in(s.Start) {
				s.Start += off
				s.End += off
				s.Words = shift(s.Words)
				out.Segments = append(out.Segments, s)
			}
		}
		for _, t := range p.Turns {
			if in(t.Start) {
				t.Start += off
				t.End += off
				out.Turns = append(out.Turns, t)
			}
		}
		if out.Language == "" {
			out.Language = p.Language
		}
		out.AudioSeconds += p.AudioSeconds
	}
	return out
}

func writeRaw(jobDir string, i int, r Result) {
	dir := filepath.Join(jobDir, "asr_raw")
	os.MkdirAll(dir, 0o755)
	raw := r.Raw
	if len(raw) == 0 {
		raw, _ = json.Marshal(r)
	}
	os.WriteFile(filepath.Join(dir, fmt.Sprintf("chunk_%02d.json", i)), raw, 0o644)
}

func hasSpeech(r Result) bool {
	if len(r.Words) > 0 {
		return true
	}
	for _, s := range r.Segments {
		if strings.TrimSpace(s.Text) != "" {
			return true
		}
	}
	return false
}

// cached returns a chunk result saved by an earlier (interrupted) run, so a
// resume never re-transcribes (or re-pays for) finished chunks.
func cached(path string) (Result, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Result{}, false
	}
	var r Result
	return r, json.Unmarshal(b, &r) == nil
}

func saveChunk(path string, r Result) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// TranscribeChunked calls the provider once, or once per chunk when the audio
// is longer than the provider accepts. Each finished chunk is saved and
// reused on resume.
func TranscribeChunked(ctx context.Context, p Provider, audioPath string, durationS float64, lang, jobDir string, split Splitter) (Result, error) {
	L := p.MaxChunkSeconds()
	chunkDir := filepath.Join(jobDir, "asr_chunks")
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		return Result{}, err
	}
	n := 1
	if durationS > L {
		n = int(math.Ceil(durationS / L))
	}
	var parts []Result
	var offsets []float64
	for i := 0; i < n; i++ {
		start := float64(i) * L
		done := filepath.Join(chunkDir, fmt.Sprintf("chunk_%02d.%s.result.json", i, p.Name()))
		if r, ok := cached(done); ok {
			parts, offsets = append(parts, r), append(offsets, start)
			continue
		}
		src := audioPath
		if n > 1 {
			src = filepath.Join(chunkDir, fmt.Sprintf("chunk_%02d.ogg", i))
			if err := split(ctx, audioPath, src, start, min(L+overlap, durationS-start)); err != nil {
				return Result{}, err
			}
		}
		r, err := p.Transcribe(ctx, src, lang)
		if err != nil {
			return Result{}, err
		}
		writeRaw(jobDir, i, r)
		if err := saveChunk(done, r); err != nil {
			return Result{}, err
		}
		parts, offsets = append(parts, r), append(offsets, start)
	}
	merged := MergeChunks(parts, offsets)
	if !hasSpeech(merged) {
		e := apperr.New(apperr.NoSpeech, "no speech found in the audio (provider %s)", p.Name())
		e.Provider = p.Name()
		return Result{}, e
	}
	return merged, nil
}
