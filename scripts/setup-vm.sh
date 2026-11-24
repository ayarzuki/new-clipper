#!/usr/bin/env bash
# Installs new-clipper's runtime dependencies (ffmpeg + yt-dlp) on an
# Ubuntu 24.04 VM. Uses apt when passwordless sudo works, otherwise drops
# static builds into ~/.local/bin. Safe to re-run.
set -euo pipefail
BIN="${HOME}/.local/bin"
mkdir -p "$BIN"
export PATH="$BIN:$PATH"

as_root() { if [ "$(id -u)" -eq 0 ]; then "$@"; else sudo -n "$@"; fi; }

if command -v ffmpeg >/dev/null && command -v ffprobe >/dev/null; then
  echo "ffmpeg already installed: $(ffmpeg -version | head -1)"
elif [ "$(id -u)" -eq 0 ] || sudo -n true 2>/dev/null; then
  echo "installing ffmpeg with apt..."
  as_root apt-get update -qq
  DEBIAN_FRONTEND=noninteractive as_root apt-get install -y -qq ffmpeg >/dev/null
else
  echo "no sudo: installing a static ffmpeg build into $BIN"
  tmp="$(mktemp -d)"
  curl -fsSL -o "$tmp/ffmpeg.tar.xz" https://johnvansickle.com/ffmpeg/releases/ffmpeg-release-amd64-static.tar.xz
  tar -xJf "$tmp/ffmpeg.tar.xz" -C "$tmp"
  cp "$tmp"/ffmpeg-*-static/ffmpeg "$tmp"/ffmpeg-*-static/ffprobe "$BIN/"
  rm -rf "$tmp"
fi

if command -v yt-dlp >/dev/null; then
  echo "yt-dlp already installed: $(yt-dlp --version)"
else
  echo "installing yt-dlp into $BIN"
  curl -fsSL -o "$BIN/yt-dlp" https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux
  chmod +x "$BIN/yt-dlp"
fi

# Local Whisper (no-key fallback): whisper.cpp's prebuilt whisper-cli.
# Override the release with WHISPER_CPP_TAG. The model downloads on first use.
WHISPER_CPP_TAG="${WHISPER_CPP_TAG:-b5907}"
WDIR="${HOME}/.local/lib/whisper.cpp"
if command -v whisper-cli >/dev/null; then
  echo "whisper-cli already installed"
else
  echo "installing whisper-cli (whisper.cpp ${WHISPER_CPP_TAG}) into $WDIR"
  tmp="$(mktemp -d)"
  curl -fsSL -o "$tmp/w.tar.gz" "https://github.com/ggml-org/whisper.cpp/releases/download/${WHISPER_CPP_TAG}/whisper-bin-ubuntu-x64.tar.gz"
  mkdir -p "$WDIR" && tar -xzf "$tmp/w.tar.gz" -C "$tmp"
  cp -a "$tmp"/whisper-bin-ubuntu-x64/. "$WDIR/"
  rm -rf "$tmp"
  # Wrapper so whisper-cli finds its bundled shared libraries.
  cat > "$BIN/whisper-cli" <<WRAP
#!/usr/bin/env bash
export LD_LIBRARY_PATH="$WDIR\${LD_LIBRARY_PATH:+:\$LD_LIBRARY_PATH}"
exec "$WDIR/whisper-cli" "\$@"
WRAP
  chmod +x "$BIN/whisper-cli"
fi

echo "make sure $BIN is on PATH (e.g. add 'export PATH=\"$BIN:\$PATH\"' to ~/.bashrc)"
if command -v new-clipper >/dev/null; then
  new-clipper doctor --offline
fi
