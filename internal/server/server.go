// Package server serves ai-clipper's unchanged web UI and its JSON API
// (a port of server.py) from the Go binary.
package server

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/ayarzuki/new-clipper/internal/web"
)

type SpawnFunc func(workDir, jobID, token string) (int, error)

type server struct {
	work   string
	spawn  SpawnFunc
	now    func() time.Time
	static fs.FS
}

func New(workDir string, spawn SpawnFunc, now func() time.Time) http.Handler {
	st, err := fs.Sub(web.Static, "static")
	if err != nil {
		panic(err)
	}
	return &server{work: workDir, spawn: spawn, now: now, static: st}
}

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "application/javascript; charset=utf-8",
	".json": "application/json; charset=utf-8",
	".svg":  "image/svg+xml",
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".mp4":  "video/mp4",
	".srt":  "text/plain; charset=utf-8",
	".ass":  "text/plain; charset=utf-8",
	".mp3":  "audio/mpeg",
}

func contentType(name string) string {
	if ct, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
		return ct
	}
	return "application/octet-stream"
}

func sendJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(v)
	body := bytes.TrimRight(buf.Bytes(), "\n")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(status)
	w.Write(body)
}

func sendError(w http.ResponseWriter, status int, msg string) {
	sendJSON(w, status, map[string]any{"error": msg})
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && p == "/api/jobs":
		s.postJob(w, r)
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		sendError(w, http.StatusNotFound, "not found")
	case p == "/api/caption-templates":
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Write(web.TemplatesJSON)
	case p == "/api/jobs":
		s.listJobs(w)
	case strings.HasPrefix(p, "/api/jobs/") && strings.Contains(p, "/srt/"):
		s.srt(w, p)
	case strings.HasPrefix(p, "/api/jobs/"):
		s.jobDetail(w, strings.Trim(strings.TrimPrefix(p, "/api/jobs/"), "/"))
	case strings.HasPrefix(p, "/work/"):
		s.workFile(w, r, strings.TrimPrefix(p, "/work/"))
	default:
		s.staticFile(w, r, p)
	}
}

func (s *server) staticFile(w http.ResponseWriter, r *http.Request, p string) {
	name := strings.TrimPrefix(p, "/")
	switch {
	case name == "":
		name = "index.html"
	case strings.HasPrefix(name, "static/"):
		name = strings.TrimPrefix(name, "static/")
	}
	if !fs.ValidPath(name) {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	b, err := fs.ReadFile(s.static, name)
	if err != nil {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Content-Type", contentType(name))
	w.Header().Set("Access-Control-Allow-Origin", "*")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}
