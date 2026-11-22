#!/usr/bin/env bash
# Real-provider smoke test. Generates ~60 s of speech with Fish TTS, muxes it
# onto a test pattern, then runs the full pipeline against the real APIs.
# Needs FISH_API_KEY and DEEPSEEK_API_KEY (GROQ_API_KEY optional) in the
# environment or ./.env. Costs a few cents. Usage: bash scripts/dev/real-smoke.sh [binary]
set -euo pipefail
cd "$(dirname "$0")/../.."
BIN="${1:-./dist/new-clipper$(go env GOEXE 2>/dev/null || true)}"
if [ -f .env ]; then set -a; . ./.env; set +a; fi
if [ -z "${FISH_API_KEY:-}" ] || [ -z "${DEEPSEEK_API_KEY:-}" ]; then
  echo "NOT RUN (no API keys): set FISH_API_KEY and DEEPSEEK_API_KEY"; exit 0
fi
OUT=.tmp/smoke; mkdir -p "$OUT"
TEXT="Most data teams lose their weekends to broken pipelines. Here is the one habit that fixed it for us. \
Every job must be idempotent. If a worker crashes halfway, you run it again and you get exactly the same result, \
no duplicates and no missing rows. That sounds simple, but it changes how you write every step. \
You stop appending blindly and start merging on a key. You stop trusting the clock and start trusting the data interval. \
The second habit is just as important. Never mutate your raw data. Keep the raw layer untouched, so you can always replay history \
when the business logic changes. Teams that follow these two rules sleep through the night. \
Teams that ignore them get paged at three in the morning. Pick your team."
curl -fsS -X POST https://api.fish.audio/v1/tts \
  -H "Authorization: Bearer ${FISH_API_KEY}" -H "Content-Type: application/json" -H "model: ${FISH_TTS_MODEL:-s2.1-pro}" \
  -d "$(printf '{"text":"%s","format":"mp3"%s}' "$TEXT" "${FISH_VOICE_ID:+,\"reference_id\":\"$FISH_VOICE_ID\"}")" \
  -o "$OUT/speech.mp3"
ffmpeg -hide_banner -loglevel error -y -f lavfi -i testsrc2=size=1280x720:rate=30 -i "$OUT/speech.mp3" \
  -shortest -c:v libx264 -preset ultrafast -pix_fmt yuv420p -c:a aac "$OUT/speech.mp4"
for asr in fish groq; do
  if [ "$asr" = groq ] && [ -z "${GROQ_API_KEY:-}" ]; then echo "skip groq (no GROQ_API_KEY)"; continue; fi
  set +e
  "$BIN" run "$OUT/speech.mp4" --asr "$asr" --max-clips 2 --job-id "smoke-$asr-$(date +%s)" --work-dir "$OUT/work" > "$OUT/$asr.json"
  code=$?
  set -e
  echo "== $asr exit=$code"
  head -c 1200 "$OUT/$asr.json"; echo
done
