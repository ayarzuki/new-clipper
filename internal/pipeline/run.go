package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/job"
)

type stageFunc func(context.Context, *job.Job, Deps) error

var stageFuncs = map[string]stageFunc{
	"ingest":    ingest,
	"asr":       asrStage,
	"normalize": normalize,
	"select":    selectStage,
	"render":    render,
	"package":   packageStage,
}

func logf(d Deps, format string, args ...any) {
	if d.Log != nil {
		fmt.Fprintf(d.Log, format+"\n", args...)
	}
}

// Run executes every stage not already done; fromStage forces a redo from
// that stage onwards. A failing stage records its error in the manifest.
func Run(ctx context.Context, j *job.Job, d Deps, fromStage string) error {
	from := -1
	if fromStage != "" {
		if from = slices.Index(job.Stages, fromStage); from < 0 {
			return apperr.New(apperr.BadInput, "--from-stage must be one of %v (got %q)", job.Stages, fromStage)
		}
	}
	for i, s := range job.Stages {
		if j.Snapshot().Stages[s] == "done" && (from < 0 || i < from) {
			logf(d, "skip %s (already done)", s)
			continue
		}
		j.Update(func(m *job.Manifest) {
			m.Status, m.Stages[s], m.Error, m.ErrorInfo = "running", "running", "", nil
		})
		logf(d, "--> Stage: %s", s)
		if err := stageFuncs[s](ctx, j, d); err != nil {
			e := apperr.As(err)
			if e.Stage == "" {
				e.Stage = s
			}
			j.Update(func(m *job.Manifest) {
				m.Stages[s], m.Status, m.Error, m.ErrorInfo = "failed", "failed", e.Message, e
			})
			return e
		}
		j.Update(func(m *job.Manifest) { m.Stages[s] = "done" })
	}
	return j.Update(func(m *job.Manifest) { m.Status, m.Progress = "done", nil })
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return apperr.New(apperr.Internal, "write %s: %v", path, err)
	}
	return os.Rename(tmp, path)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return apperr.New(apperr.Internal, "read %s: %v (re-run from an earlier stage)", path, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return apperr.New(apperr.Internal, "parse %s: %v", path, err)
	}
	return nil
}
