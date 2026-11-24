package server

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/captions"
	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/naming"
	"github.com/ayarzuki/new-clipper/internal/transcript"
)

func validID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\:`)
}

func readMap(path string) map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

func pick(maps []map[string]any, key string, def any) any {
	for _, m := range maps {
		if v, ok := m[key]; ok && v != nil && v != "" {
			return v
		}
	}
	return def
}

func defaultStages() map[string]any {
	out := map[string]any{}
	for _, s := range job.Stages {
		out[s] = "done"
	}
	return out
}

// reap marks a job whose worker died as failed before it is reported.
func (s *server) reap(id string) {
	if j, err := job.Open(s.work, id); err == nil {
		job.ReapIfStale(j, time.Now())
	}
}

func (s *server) listJobs(w http.ResponseWriter) {
	entries, _ := os.ReadDir(s.work)
	sort.Slice(entries, func(a, b int) bool { return entries[a].Name() < entries[b].Name() })
	jobs := []map[string]any{}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		dir := filepath.Join(s.work, name)
		manifest, meta := readMap(filepath.Join(dir, "manifest.json")), readMap(filepath.Join(dir, "metadata.json"))
		if manifest == nil && meta == nil {
			continue
		}
		if st, _ := manifest["status"].(string); st == "queued" || st == "running" {
			s.reap(name)
			manifest = readMap(filepath.Join(dir, "manifest.json"))
		}
		both := []map[string]any{manifest, meta}
		clipCount := pick([]map[string]any{manifest}, "clip_count", 0)
		if clips, ok := meta["clips"].([]any); ok {
			clipCount = len(clips)
		}
		jobs = append(jobs, map[string]any{
			"job_id": pick(both, "job_id", name), "source": pick(both, "source", "Unknown source"),
			"status": pick([]map[string]any{manifest}, "status", "done"), "clip_count": clipCount,
			"created": pick([]map[string]any{manifest}, "created", "2026-09-22T00:00:00Z"),
			"stages":  pick([]map[string]any{manifest}, "stages", defaultStages()),
		})
	}
	sendJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *server) jobDetail(w http.ResponseWriter, id string) {
	dir := filepath.Join(s.work, id)
	if st, err := os.Stat(dir); !validID(id) || err != nil || !st.IsDir() {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	s.reap(id)
	manifest, meta := readMap(filepath.Join(dir, "manifest.json")), readMap(filepath.Join(dir, "metadata.json"))
	if manifest == nil && meta == nil {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	var tr json.RawMessage = []byte("[]")
	if b, err := os.ReadFile(filepath.Join(dir, "transcript.json")); err == nil && json.Valid(b) {
		tr = b
	}
	clips, _ := meta["clips"].([]any)
	if clips == nil {
		clips = []any{}
	}
	for _, c := range clips {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if _, ok := cm["duration"]; !ok {
			end, _ := cm["end"].(float64)
			start, _ := cm["start"].(float64)
			cm["duration"] = int(end - start)
		}
		if _, ok := cm["duration_s"]; !ok {
			cm["duration_s"] = cm["duration"]
		}
		if _, ok := cm["virality_score"]; !ok {
			if v, ok := cm["score"]; ok {
				cm["virality_score"] = v
			}
		}
		if _, ok := cm["score"]; !ok {
			if v, ok := cm["virality_score"]; ok {
				cm["score"] = v
			}
		}
		if _, ok := cm["caption_template"]; !ok {
			cm["caption_template"] = "karaoke-classic"
		}
	}
	both := []map[string]any{manifest, meta}
	var errVal any
	if e, ok := manifest["error"]; ok {
		errVal = e
	}
	sendJSON(w, http.StatusOK, map[string]any{
		"job_id": id, "source": pick(both, "source", "Unknown"), "status": pick(both, "status", "done"),
		"error": errVal, "duration_s": pick(both, "duration_s", 0),
		"stages": pick([]map[string]any{manifest}, "stages", defaultStages()), "transcript": tr, "clips": clips,
	})
}

func (s *server) srt(w http.ResponseWriter, p string) {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) != 5 {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	id := parts[2]
	clipID, err := strconv.Atoi(parts[4])
	if err != nil {
		sendError(w, http.StatusBadRequest, "Invalid clip id")
		return
	}
	dir := filepath.Join(s.work, id)
	meta := readMap(filepath.Join(dir, "metadata.json"))
	if !validID(id) || meta == nil {
		sendError(w, http.StatusNotFound, "Job not found")
		return
	}
	var sents []transcript.Sentence
	if b, err := os.ReadFile(filepath.Join(dir, "transcript.json")); err == nil {
		json.Unmarshal(b, &sents)
	}
	clips, _ := meta["clips"].([]any)
	for _, c := range clips {
		cm, _ := c.(map[string]any)
		if n, _ := cm["id"].(float64); int(n) != clipID {
			continue
		}
		start, _ := cm["start"].(float64)
		end, ok := cm["end"].(float64)
		if !ok {
			d, ok := cm["duration"].(float64)
			if !ok {
				d = 30
			}
			end = start + d
		}
		body := captions.BuildSRT(sents, start, end)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="clip_%d.srt"`, clipID))
		w.Header().Set("Access-Control-Allow-Origin", "*")
		io.WriteString(w, body)
		return
	}
	sendError(w, http.StatusNotFound, "Clip not found")
}

func num(body map[string]any, key string, def int) int {
	if v, ok := body[key].(float64); ok && v != 0 {
		return int(v)
	}
	if v, ok := body[key].(string); ok {
		if n, err := strconv.Atoi(v); err == nil && n != 0 {
			return n
		}
	}
	return def
}

func str(body map[string]any, def string, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := body[k]; ok && v != nil && v != "" {
			s, isStr := v.(string)
			return s, isStr
		}
	}
	return def, true
}

func (s *server) postJob(w http.ResponseWriter, r *http.Request) {
	// A JSON content type forces a CORS preflight, which this server never
	// grants, so a web page cannot start (paid) jobs through an ssh tunnel.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		sendError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if len(raw) == 0 {
		sendError(w, http.StatusBadRequest, "Request body required")
		return
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		sendError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	input, isStr := str(body, "", "url_or_path", "url", "input")
	if !isStr || strings.TrimSpace(input) == "" {
		sendError(w, http.StatusBadRequest, "url_or_path is required")
		return
	}
	if strings.ContainsAny(input, "\x00\n\r") {
		sendError(w, http.StatusBadRequest, "invalid characters in url_or_path")
		return
	}
	lang, _ := str(body, "en", "language", "lang")
	mode, _ := str(body, "fake", "mode")
	targetLen := num(body, "target_len_s", num(body, "target_len", 45))
	id := naming.JobID(input, s.now())
	token := job.NewToken()
	if err := job.AcquireSlot(s.work, id, token, time.Now()); err != nil {
		if e := apperr.As(err); e.Code == apperr.Busy {
			sendJSON(w, http.StatusConflict, map[string]any{"error": "a job is already running", "job_id": e.JobID})
			return
		}
		sendError(w, http.StatusInternalServerError, err.Error())
		return
	}
	opts := job.Options{Input: input, Fake: mode == "fake", ASR: "auto", Lang: lang, Template: "karaoke-classic",
		TargetLen: targetLen, MaxClips: num(body, "max_clips", 10), HookVoice: "auto", Layout: "auto", Captions: "auto"}
	j, err := job.Create(s.work, id, opts, time.Now())
	if err != nil {
		job.ReleaseSlot(s.work, id, token)
		sendError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := s.spawn(s.work, id, token); err != nil {
		job.ReleaseSlot(s.work, id, token)
		j.Update(func(m *job.Manifest) { m.Status, m.Error = "failed", "could not start worker: "+err.Error() })
		sendError(w, http.StatusInternalServerError, "could not start worker: "+err.Error())
		return
	}
	sendJSON(w, http.StatusCreated, map[string]any{"job_id": id, "mode": mode, "status": "queued"})
}
