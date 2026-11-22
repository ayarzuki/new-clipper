# Builds the Linux binary for the agent VM plus a native Windows binary.
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")
$version = (git describe --always --dirty 2>$null)
if (-not $version) { $version = "dev" }
$ldflags = "-s -w -X main.Version=$version"
New-Item -ItemType Directory -Force dist | Out-Null
$env:CGO_ENABLED = "0"
$env:GOOS = "linux"; $env:GOARCH = "amd64"
go build -trimpath -ldflags $ldflags -o dist/new-clipper-linux-amd64 ./cmd/new-clipper
Remove-Item Env:GOOS; Remove-Item Env:GOARCH
go build -trimpath -ldflags $ldflags -o dist/new-clipper.exe ./cmd/new-clipper
Write-Output "built dist/new-clipper-linux-amd64 and dist/new-clipper.exe ($version)"
