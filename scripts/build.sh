#!/usr/bin/env bash
# Builds the Linux binary for the agent VM plus a native binary for this machine.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="$(git describe --always --dirty 2>/dev/null || echo dev)"
LDFLAGS="-s -w -X main.Version=${VERSION}"
mkdir -p dist
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o dist/new-clipper-linux-amd64 ./cmd/new-clipper
CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "dist/new-clipper$(go env GOEXE)" ./cmd/new-clipper
echo "built dist/new-clipper-linux-amd64 and dist/new-clipper$(go env GOEXE) (${VERSION})"
