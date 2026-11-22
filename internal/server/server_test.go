package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ayarzuki/new-clipper/internal/job"
	"github.com/ayarzuki/new-clipper/internal/web"
)

var fixedNow = func() time.Time { return time.Date(2026, 11, 22, 10, 15, 0, 0, time.Local) }

type spawnRec struct{ ids []string }

func (s *spawnRec) spawn(workDir, id, token string) (int, error) {
	if token == "" {
		panic("server must hand the worker a slot token")
	}
	s.ids = append(s.ids, id)
	return 1, nil
}

func setup(t *testing.T) (*httptest.Server, string, *spawnRec) {
	t.Helper()
	work := t.TempDir()
	dst := filepath.Join(work, "demo-job")
	os.MkdirAll(dst, 0o755)
	for _, f := range []string{"manifest.json", "metadata.json", "transcript.json"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "work", "demo-job", f))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dst, f), b, 0o644)
	}
	rec := &spawnRec{}
	srv := httptest.NewServer(New(work, rec.spawn, fixedNow))
	t.Cleanup(srv.Close)
	return srv, work, rec
}

func get(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func post(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func strictJSON(t *testing.T, s string, v any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(s))
	if err := dec.Decode(v); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if dec.More() {
		t.Fatal("trailing garbage after JSON")
	}
}

func TestVerifyPyParity(t *testing.T) {
	srv, _, _ := setup(t)
	code, body, _ := get(t, srv.URL+"/")
	if code != 200 {
		t.Fatalf("GET / = %d", code)
	}
	for _, s := range []string{"AI Clipper", "Start clipping", "Virality"} {
		if !strings.Contains(body, s) {
			t.Errorf("home missing %q", s)
		}
	}
	_, body, h := get(t, srv.URL+"/api/jobs")
	var jobs struct {
		Jobs []map[string]any `json:"jobs"`
	}
	strictJSON(t, body, &jobs)
	if len(jobs.Jobs) != 1 || jobs.Jobs[0]["job_id"] != "demo-job" || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("jobs %v", jobs)
	}
	_, body, _ = get(t, srv.URL+"/api/jobs/demo-job")
	var d struct {
		Clips []struct {
			Score    float64 `json:"virality_score"`
			Duration float64 `json:"duration"`
			Template string  `json:"caption_template"`
		} `json:"clips"`
		Transcript []any `json:"transcript"`
		Error      any   `json:"error"`
	}
	strictJSON(t, body, &d)
	scores, durs := []float64{}, []float64{}
	for _, c := range d.Clips {
		scores, durs = append(scores, c.Score), append(durs, c.Duration)
		if c.Template == "" {
			t.Error("clip missing caption_template")
		}
	}
	if !reflect.DeepEqual(scores, []float64{88, 72, 45}) || !reflect.DeepEqual(durs, []float64{41, 75, 12}) || len(d.Transcript) == 0 || d.Error != nil {
		t.Fatalf("scores %v durations %v transcript %d error %v", scores, durs, len(d.Transcript), d.Error)
	}
	if !strings.Contains(body, `"error": null`) {
		t.Fatal("error must be present as null")
	}
	code, body, h = get(t, srv.URL+"/api/jobs/demo-job/srt/1")
	if code != 200 || !strings.HasPrefix(strings.ReplaceAll(body, "\r\n", "\n"), "1\n00:00:00") ||
		!strings.HasPrefix(h.Get("Content-Type"), "text/plain") || !strings.Contains(h.Get("Content-Disposition"), `filename="clip_1.srt"`) {
		t.Fatalf("srt %d %q %v", code, body, h)
	}
	_, body, _ = get(t, srv.URL+"/job.html?id=demo-job")
	for _, s := range []string{"The 3 rules of great data pipelines", "Download MP4", "Copy caption"} {
		if !strings.Contains(body, s) {
			t.Errorf("job page missing %q", s)
		}
	}
	if code, _, h := get(t, srv.URL+"/static/app.js"); code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "application/javascript") {
		t.Fatalf("static js %d %v", code, h)
	}
	if code, _, _ := get(t, srv.URL+"/styles.css"); code != 200 {
		t.Fatalf("root-relative static %d", code)
	}
}

func TestSRTErrors(t *testing.T) {
	srv, _, _ := setup(t)
	if code, body, _ := get(t, srv.URL+"/api/jobs/demo-job/srt/x"); code != 400 || !strings.Contains(body, "Invalid clip id") {
		t.Fatalf("%d %s", code, body)
	}
	if code, body, _ := get(t, srv.URL+"/api/jobs/demo-job/srt/9"); code != 404 || !strings.Contains(body, "Clip not found") {
		t.Fatalf("%d %s", code, body)
	}
	if code, _, _ := get(t, srv.URL+"/api/jobs/nope/srt/1"); code != 404 {
		t.Fatalf("%d", code)
	}
}

func TestCaptionTemplatesEndpoint(t *testing.T) {
	srv, _, _ := setup(t)
	code, body, _ := get(t, srv.URL+"/api/caption-templates")
	var ts []any
	strictJSON(t, body, &ts)
	if code != 200 || len(ts) != 8 || !bytes.Equal([]byte(body), web.TemplatesJSON) {
		t.Fatalf("%d len %d", code, len(ts))
	}
}

func TestPostJobs(t *testing.T) {
	srv, work, rec := setup(t)
	code, m := post(t, srv.URL+"/api/jobs", `{"url_or_path":"fake:mytest","language":"en","target_len_s":45,"max_clips":10,"mode":"fake"}`)
	if code != 201 || m["job_id"] != "fake-mytest-20261122-101500" || m["mode"] != "fake" || m["status"] != "queued" {
		t.Fatalf("%d %v", code, m)
	}
	if len(rec.ids) != 1 || rec.ids[0] != "fake-mytest-20261122-101500" {
		t.Fatalf("spawned %v", rec.ids)
	}
	j, err := job.Open(work, "fake-mytest-20261122-101500")
	if err != nil || !j.M.Options.Fake || j.M.Source != "fake:mytest" || j.M.Status != "queued" || j.M.TargetLenS != 45 {
		t.Fatalf("%+v %v", j, err)
	}
}

func TestPostJobsValidation(t *testing.T) {
	srv, _, _ := setup(t)
	if code, m := post(t, srv.URL+"/api/jobs", `{"url_or_path":"  "}`); code != 400 || m["error"] != "url_or_path is required" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := post(t, srv.URL+"/api/jobs", `{"url_or_path":"a\nb"}`); code != 400 || m["error"] != "invalid characters in url_or_path" {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := post(t, srv.URL+"/api/jobs", `{bad`); code != 400 || !strings.HasPrefix(m["error"].(string), "Invalid JSON") {
		t.Fatalf("%d %v", code, m)
	}
	if code, m := post(t, srv.URL+"/api/jobs", ``); code != 400 || m["error"] != "Request body required" {
		t.Fatalf("%d %v", code, m)
	}
}

func TestPostJobsBusy(t *testing.T) {
	srv, work, _ := setup(t)
	x, _ := job.Create(work, "x", job.Options{}, time.Now())
	x.Update(func(m *job.Manifest) { m.Status, m.Heartbeat = "running", time.Now().UTC().Format(time.RFC3339) })
	job.AcquireSlot(work, "x", "tx", time.Now())
	if code, m := post(t, srv.URL+"/api/jobs", `{"url_or_path":"fake:a","mode":"fake"}`); code != 409 || m["error"] != "a job is already running" || m["job_id"] != "x" {
		t.Fatalf("%d %v", code, m)
	}
}

func TestPostJobsInjectionInert(t *testing.T) {
	srv, work, rec := setup(t)
	code, m := post(t, srv.URL+"/api/jobs", `{"url_or_path":"x; echo pwned > pwned.txt","mode":"real"}`)
	if code != 201 || len(rec.ids) != 1 {
		t.Fatalf("%d %v", code, m)
	}
	j, _ := job.Open(work, m["job_id"].(string))
	if j.M.Options.Input != "x; echo pwned > pwned.txt" || j.M.Options.Fake || j.M.Options.ASR != "fish" || j.M.Options.Lang != "en" {
		t.Fatalf("%+v", j.M.Options)
	}
}

func TestUnknownJob404(t *testing.T) {
	srv, _, _ := setup(t)
	for _, p := range []string{"/api/jobs/nope", "/api/jobs/..", "/nope.html"} {
		code, body, _ := get(t, srv.URL+p)
		if code != 404 || !strings.Contains(body, `"error": "not found"`) {
			t.Errorf("%s: %d %s", p, code, body)
		}
	}
}

func TestWorkFilesRangeAndTraversal(t *testing.T) {
	srv, _, _ := setup(t)
	req, _ := http.NewRequest("GET", srv.URL+"/work/demo-job/manifest.json", nil)
	req.Header.Set("Range", "bytes=0-9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 206 || len(b) != 10 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("range: %d %d %v", resp.StatusCode, len(b), resp.Header)
	}
	for _, p := range []string{"/work/../go.mod", "/work/demo-job/..%2f..%2fgo.mod", "/work/demo-job", "/work/nope.mp4"} {
		if code, _, _ := get(t, srv.URL+p); code != 404 {
			t.Errorf("%s = %d, want 404", p, code)
		}
	}
}

func TestStaleJobReapedOnRead(t *testing.T) {
	srv, work, _ := setup(t)
	s, _ := job.Create(work, "s", job.Options{}, time.Now().Add(-10*time.Minute))
	s.Update(func(m *job.Manifest) { m.Status = "running" })
	_, body, _ := get(t, srv.URL+"/api/jobs/s")
	if !strings.Contains(body, `"status": "failed"`) || !strings.Contains(body, "worker died") {
		t.Fatalf("%s", body)
	}
}

func TestPostJobsRequiresJSONContentType(t *testing.T) {
	srv, _, rec := setup(t)
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", ""} {
		req, _ := http.NewRequest("POST", srv.URL+"/api/jobs", strings.NewReader(`{"url_or_path":"fake:x","mode":"fake"}`))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 415 {
			t.Errorf("Content-Type %q: status %d, want 415", ct, resp.StatusCode)
		}
	}
	if len(rec.ids) != 0 {
		t.Fatalf("no job may start without a JSON content type: %v", rec.ids)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/api/jobs", strings.NewReader(`{"url_or_path":"fake:y","mode":"fake"}`))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("JSON with charset must be accepted: %d", resp.StatusCode)
	}
}
