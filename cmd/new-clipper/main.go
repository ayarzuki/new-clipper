package main

import (
	"os"
	"path/filepath"

	"github.com/ayarzuki/new-clipper/internal/cli"
	"github.com/ayarzuki/new-clipper/internal/config"
)

var Version = "dev"

func main() {
	paths := []string{".env"}
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), ".env"))
	}
	config.LoadDotEnv(paths...)
	cli.Version = Version
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
