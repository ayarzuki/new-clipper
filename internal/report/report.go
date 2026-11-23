// Package report shapes what agents read: metadata.json (the UI contract)
// and the single JSON object every CLI command prints.
package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/job"
)

// MetaClip is one metadata.json clip: ai-clipper's keys plus additive
// hook_voice, poster and reason.
type MetaClip struct {
	ID              int      `json:"id"`
	Start           float64  `json:"start"`
	End             float64  `json:"end"`
	Duration        int      `json:"duration"`
	DurationS       float64  `json:"duration_s"`
	ViralityScore   int      `json:"virality_score"`
	Score           int      `json:"score"`
	CaptionTemplate string   `json:"caption_template"`
	Title           string   `json:"title"`
	Hook            string   `json:"hook"`
	Caption         string   `json:"caption"`
	Hashtags        []string `json:"hashtags"`
	Filename        string   `json:"filename"`
	SRT             string   `json:"srt"`
	HookVoice       bool     `json:"hook_voice"`
	Poster          string   `json:"poster"`
	Reason          string   `json:"reason"`
}

type Metadata struct {
	JobID     string     `json:"job_id"`
	Source    string     `json:"source"`
	DurationS float64    `json:"duration_s"`
	Clips     []MetaClip `json:"clips"`
}

type Clip struct {
	ID            int      `json:"id"`
	File          string   `json:"file"`
	SRT           string   `json:"srt"`
	Poster        string   `json:"poster"`
	Start         float64  `json:"start"`
	End           float64  `json:"end"`
	DurationS     float64  `json:"duration_s"`
	Title         string   `json:"title"`
	Hook          string   `json:"hook"`
	Caption       string   `json:"caption"`
	Hashtags      []string `json:"hashtags"`
	ViralityScore int      `json:"virality_score"`
	Reason        string   `json:"reason"`
}

type Result struct {
	OK          bool              `json:"ok"`
	JobID       string            `json:"job_id"`
	Status      string            `json:"status"`
	WorkDir     string            `json:"work_dir"`
	Source      string            `json:"source"`
	DurationS   float64           `json:"duration_s"`
	ASRProvider string            `json:"asr_provider,omitempty"`
	HookVoice   bool              `json:"hook_voice"`
	Layout      string            `json:"layout,omitempty"`
	Stages      map[string]string `json:"stages"`
	Progress    *job.Progress     `json:"progress,omitempty"`
	Clips       []Clip            `json:"clips"`
	Usage       job.Usage         `json:"usage"`
	Warnings    []string          `json:"warnings"`
	Error       string            `json:"error,omitempty"`
	ErrorInfo   *apperr.Error     `json:"error_info,omitempty"`
}

func ReadMetadata(jobDir string) (Metadata, error) {
	var m Metadata
	b, err := os.ReadFile(filepath.Join(jobDir, "metadata.json"))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}

func Build(j *job.Job) (Result, error) {
	m := j.Snapshot()
	dir, err := filepath.Abs(j.Dir)
	if err != nil {
		return Result{}, err
	}
	r := Result{
		OK: true, JobID: m.JobID, Status: m.Status, WorkDir: dir, Source: m.Source, DurationS: m.DurationS,
		ASRProvider: m.ASRProvider, HookVoice: m.HookVoice, Layout: m.Layout, Stages: m.Stages, Progress: m.Progress,
		Clips: []Clip{}, Usage: m.Usage, Warnings: m.Warnings, Error: m.Error, ErrorInfo: m.ErrorInfo,
	}
	if r.Warnings == nil {
		r.Warnings = []string{}
	}
	meta, err := ReadMetadata(j.Dir)
	if err != nil {
		return r, nil
	}
	for _, c := range meta.Clips {
		nn := strings.TrimSuffix(filepath.Base(c.Filename), filepath.Ext(c.Filename))
		if i := strings.IndexByte(nn, '_'); i > 0 {
			nn = nn[:i]
		}
		r.Clips = append(r.Clips, Clip{
			ID: c.ID, File: filepath.Join(dir, filepath.FromSlash(c.Filename)),
			SRT:    filepath.Join(dir, "clips", nn+".srt"),
			Poster: filepath.Join(dir, filepath.FromSlash(c.Poster)),
			Start:  c.Start, End: c.End, DurationS: c.DurationS, Title: c.Title, Hook: c.Hook, Caption: c.Caption,
			Hashtags: c.Hashtags, ViralityScore: c.ViralityScore, Reason: c.Reason,
		})
	}
	return r, nil
}

func Error(jobID string, err error) map[string]any {
	out := map[string]any{"ok": false, "error": apperr.As(err)}
	if jobID != "" {
		out["job_id"] = jobID
	}
	return out
}
