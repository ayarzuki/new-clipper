package server

import (
	"net/http"
	"os"
	"path/filepath"
)

// workFile serves job artifacts with Range support. os.Root confines every
// lookup to the work dir, so ".." and symlinks cannot escape it.
func (s *server) workFile(w http.ResponseWriter, r *http.Request, rel string) {
	root, err := os.OpenRoot(s.work)
	if err != nil {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		sendError(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Content-Type", contentType(st.Name()))
	w.Header().Set("Access-Control-Allow-Origin", "*")
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}
