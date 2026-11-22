package cli

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/ayarzuki/new-clipper/internal/config"
	"github.com/ayarzuki/new-clipper/internal/server"
)

func serveAddr(cfg config.Config) string { return "127.0.0.1:" + strconv.Itoa(cfg.Port) }

func cmdServe(e env, args []string) int {
	fs := newFlags("serve")
	addr := fs.String("addr", serveAddr(e.cfg), "listen address")
	workDir := addWorkDir(fs, e.cfg)
	if _, err := ParseInterspersed(fs, args); err != nil {
		return e.fail("", err)
	}
	wd, _ := filepath.Abs(*workDir)
	h := server.New(wd, func(workDir, id, token string) (int, error) { return Spawn(exe(), workDir, id, token, "") }, time.Now)
	e.emit(map[string]any{"ok": true, "url": "http://" + *addr, "work_dir": wd})
	fmt.Fprintf(e.stderr, "AI Clipper server listening on http://%s\n", *addr)
	if err := http.ListenAndServe(*addr, h); err != nil {
		fmt.Fprintf(e.stderr, "serve: %v\n", err)
		return 1
	}
	return 0
}
