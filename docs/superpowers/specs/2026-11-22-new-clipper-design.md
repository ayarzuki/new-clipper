# new-clipper — Design

Date: 2026-11-22 · Status: draft for approval · Replaces: `../ai-clipper` (Python, left untouched)

## 1. Intent

`ai-clipper` turns a long video (YouTube URL or local file) into ready-to-post 9:16 shorts with burned captions, a hook line, and post metadata. It works, but it was built for a laptop and needed too much CPU/RAM for the target machine.

`new-clipper` is a Go rewrite that must run well on a **small agent VM**: 2 vCPU (AMD EPYC, x86-64), 8 GB RAM, ~100 GB disk, Ubuntu 24.04, **no GPU**, outbound internet available. **The user is an AI agent** (Muse or Hermes) calling it as a command; a human may occasionally look at results through the web UI.

Key finding behind the design: Python was never the heavy part — ffmpeg is. The resource win comes from fixing *how* ffmpeg and files are used (no full re-encode on ingest, 1080p download cap, streaming uploads, bounded threads), not from the language. Go is chosen for a single static binary, a strong stdlib, and easy cross-compilation.

## 2. Goals / non-goals / anti-goals

**Goals**
1. Same pipeline outcome as `ai-clipper`: ingest → transcribe → normalize → select → render → package.
2. Agent-first CLI: JSON result on stdout, progress on stderr, documented exit codes, background mode for long jobs, resumable.
3. Transcription switchable between **Fish Audio** (default) and **Groq**.
4. **Hook voice-over:** Fish Audio TTS reads each clip's ≤7-word hook over the first ~3 s while the original audio is ducked underneath.
5. Fits the VM: one job at a time, peak memory well under 2 GB, no GPU, no Python/Node on the VM.
6. The existing web UI keeps working **unchanged** via `new-clipper serve` (same API shape as `server.py`).
7. `--fake` mode: deterministic, offline, no keys — exercises real ffmpeg mechanics.
8. A `SKILL.md` that teaches an agent how to use the tool.

**Non-goals (v1)**
- Auto-posting to TikTok/Reels/Shorts.
- Dubbing / replacing the speaker's voice; translation.
- Face/speaker-tracking reframe, zoom punch-ins, B-roll.
- Local (on-VM) ASR or LLM.
- Map-reduce clip selection for transcripts > ~4 h (DeepSeek's 1M context covers far beyond the VM's practical video length; > 4 h → clear error).
- Multiple concurrent jobs.

**Anti-goals (failure even if it "works")**
- A job that silently produces wrong output (wrong provider model, swallowed HTTP errors, clips cut mid-sentence) instead of failing loudly.
- Output an agent must scrape from logs to understand.
- Starving the VM so the agent itself becomes unresponsive while rendering.
- A crashed worker that leaves the system permanently "busy".

## 3. Constraints

- Target: `linux/amd64`, Ubuntu 24.04, 2 vCPU / 8 GB. Dev machine: Windows 11 (must also build and run fake mode there).
- Runtime deps on the VM: `ffmpeg` + `ffprobe` (with libass, libx264, libopus) and `yt-dlp` only. No sudo is assumed (see §11).
- Go 1.26 (installed on the dev machine). Go stdlib preferred; third-party modules only with a strong reason (none planned).
- API keys from env or a `.env` file: `FISH_API_KEY`, `GROQ_API_KEY`, `DEEPSEEK_API_KEY`. Never committed.
- Web UI files are copied byte-for-byte from `ai-clipper/static/`; API responses stay shape-compatible (additive fields only).

## 4. Approaches considered

| Approach | Trade-off | Verdict |
|---|---|---|
| **Go, single static binary, runs ffmpeg/ffprobe/yt-dlp as subprocesses** | Stdlib covers HTTP server, streaming multipart, JSON, exec, embed. Cross-compiles from Windows in seconds. ~10 MB binary, ~10–20 MB idle RAM. | **Chosen by the user.** |
| Rust, same subprocess architecture | Same real-world CPU/RAM (ffmpeg does >95% of the work). Not installed; cross-compile needs extra tooling; slow builds on 2 vCPU. Gain is compile-time strictness only. | Not chosen. |
| Go/Rust linking libav* (ffmpeg as a library) | Saves only process-spawn time (ms vs minutes of encoding); needs cgo, breaks static builds, much more code and crash surface. | Ruled out. |

## 5. Decided by the user

- Language: **Go**. New folder + new repo named `new-clipper`.
- Runner: Muse or Hermes agent (CLI is the product; web UI optional).
- VM has internet → cloud APIs stay.
- Fish Audio for **both**: switchable transcription provider **and** hook voice-over.
- Voice-over scope: read the 7-word hook over the first ~3 s, original audio turned down underneath. Nothing bigger.

## 6. Design

### 6.1 Repo layout

```
new-clipper/
  cmd/new-clipper/main.go         # CLI entry, subcommand dispatch
  internal/config/                # env + .env loading, defaults
  internal/job/                   # workspace, manifest (atomic writes), lock, heartbeat
  internal/pipeline/              # stage runner + one file per stage
  internal/media/                 # ffmpeg/ffprobe/yt-dlp wrappers (niced, bounded threads)
  internal/asr/                   # Provider interface; fish.go, groq.go, fake.go; chunking
  internal/llm/                   # DeepSeek client, prompt, response validation/snap
  internal/tts/                   # Fish TTS client, fake tone
  internal/captions/              # ASS + SRT builders, template loading, font mapping
  internal/server/                # `serve`: API + embedded static UI + file serving
  internal/web/static/            # copied from ai-clipper/static (embedded)
  assets/fonts/                   # bundled OFL fonts + licence files (embedded)
  work/demo-job/                  # mock fixture copied from ai-clipper (UI + contract test)
  scripts/build.sh, build.ps1     # cross-compile to dist/new-clipper-linux-amd64
  scripts/setup-vm.sh             # installs ffmpeg + yt-dlp on the VM (see §11)
  SKILL.md                        # agent instructions (§6.10)
  README.md, .env.example, .gitignore
  docs/superpowers/specs/         # this document
```

### 6.2 CLI

All commands print **one JSON object on stdout**; human-readable progress lines go to **stderr**.

```
new-clipper run <url|file> [flags]        # foreground; resumes if --job-id exists
new-clipper start <url|file> [flags]      # same flags; detaches a worker, returns {job_id,status:"queued"} at once
new-clipper status <job_id>               # current manifest + clips (if done)
new-clipper wait <job_id> [--timeout 300s]# blocks until done/failed or timeout
new-clipper resume <job_id> [--from-stage <stage>]   # reuses options stored in the manifest
new-clipper list                          # all jobs (summary)
new-clipper clean <job_id>|--done         # delete downloaded source + audio of finished jobs, keep clips; never deletes a user's local input file
new-clipper templates                     # caption template ids + names
new-clipper doctor                        # checks ffmpeg/ffprobe/yt-dlp/libass/fonts/keys/API reachability
new-clipper serve [--addr 127.0.0.1:8765] # web UI + API
new-clipper version
```

Flags for `run`/`start`:

| Flag | Default | Notes |
|---|---|---|
| `--fake` | off | Offline deterministic pipeline (§6.9). Input arg becomes the job id. |
| `--job-id` | generated | `<slug≤24>-YYYYMMDD-HHMMSS` (same rule as `server.py`). |
| `--asr fish\|groq` | `fish` | Transcription provider. No silent fallback to the other. |
| `--lang <iso639-1>` | auto | Hint to ASR; LLM writes title/hook/caption in this language (or the detected one). |
| `--template <id>` | `karaoke-classic` | One of the 8 caption templates. |
| `--target-len <s>` | 45 | Passed into the LLM prompt (the Python version ignored it). |
| `--max-clips <n>` | 10 | |
| `--hook-voice auto\|on\|off` | `auto` | `auto` = on when `FISH_API_KEY` is set, else off with a warning. |
| `--voice <fish_voice_id>` | env `FISH_VOICE_ID` | Fish `reference_id`. |
| `--cookies <file>` | env `YTDLP_COOKIES` | Passed to yt-dlp (YouTube often blocks cloud IPs). |
| `--from-stage <stage>` | — | Force redo from that stage. |
| `--work-dir <dir>` | env `CLIPPER_WORK_DIR` or `./work` | |

**Result JSON** (`run`, `wait`, `status` when done):

```json
{
  "ok": true,
  "job_id": "podcast-ep12-20261122-101500",
  "status": "done",
  "work_dir": "/home/agent/work/podcast-ep12-20261122-101500",
  "source": "https://youtube.com/watch?v=...",
  "duration_s": 3612.4,
  "asr_provider": "fish",
  "hook_voice": true,
  "stages": {"ingest":"done","asr":"done","normalize":"done","select":"done","render":"done","package":"done"},
  "clips": [{
    "id": 1, "file": "/abs/.../clips/01_why_etl_fails.mp4", "srt": "/abs/.../clips/01.srt",
    "poster": "/abs/.../clips/01_poster.jpg", "start": 812.3, "end": 856.9, "duration_s": 44.6,
    "title": "...", "hook": "...", "caption": "...", "hashtags": ["#..."],
    "virality_score": 88, "reason": "..."
  }],
  "usage": {"asr_audio_s": 3612.4, "llm_input_tokens": 14210, "llm_output_tokens": 2380, "tts_bytes": 412},
  "warnings": []
}
```

**Error JSON + exit codes:**

```json
{"ok": false, "job_id": "...", "error": {"code": "provider_error", "provider": "fish", "stage": "asr",
 "http_status": 401, "message": "Fish ASR HTTP 401: ...", "retryable": false, "hint": "check FISH_API_KEY"}}
```

| Exit | `error.code` | Meaning | `retryable` |
|---|---|---|---|
| 0 | — | done (or `start`/`status` succeeded) | — |
| 1 | `internal` | bug / unexpected | false |
| 2 | `bad_input` | bad flags, file not found, unsupported URL, job not found | false |
| 3 | `config` | missing key, missing ffmpeg/yt-dlp/libass | false |
| 4 | `provider_error` | Fish/Groq/DeepSeek failed after retries, or returned unusable output | true on 429/5xx/timeouts, false on 4xx |
| 5 | `media_error` | download failed (incl. YouTube bot-check → hint `--cookies` or local file), ffmpeg failed | depends |
| 6 | `busy` | another job is running (`job_id` of that job included) | true |
| 7 | `still_running` | `wait` hit its timeout; job continues | true |
| 8 | `no_speech` | transcript empty | false |

### 6.3 Job workspace & manifest

```
work/<job_id>/
  manifest.json     # status, stages, options, pid, heartbeat, error, progress, usage
  source.mp4        # only for URL downloads; local files are referenced in place (path in manifest)
  audio.ogg         # 16 kHz mono Opus 32 kbps (~14 MB/hour)
  audio_chunks/     # only when chunking was needed
  asr_raw/*.json    # raw provider responses (debugging; one per chunk)
  transcript.json   # normalized sentences with word timings
  segments.json     # validated LLM clip selection
  clips/NN_slug.mp4, NN.ass, NN.srt, NN_poster.jpg, NN_hook.mp3
  metadata.json     # same shape as ai-clipper (UI contract)
  run.log           # worker stderr (background jobs)
```

- Manifest keeps all `ai-clipper` keys (`job_id, source, status, clip_count, created, target_len_s, duration_s, stages, error`) and adds: `options` (every run flag, so `resume` replays them — the Python `resume` forced fake mode), `pid`, `heartbeat` (RFC3339, refreshed every 15 s by the worker), `progress` (`{"stage":"render","done":3,"total":10}`), `usage`, `warnings`.
- **Atomic writes**: write `manifest.json.tmp` then rename. One writer goroutine per worker (mutex).
- **Busy guard / stale detection**: a job counts as running if `status ∈ {queued, running}` **and** its heartbeat is < 60 s old (queued jobs get a 60 s grace from `created`). A job with an older heartbeat is marked `failed` with `error: "worker died (pid N, last heartbeat T)"` the next time anyone reads it. Fixes the Python bug where a crashed worker blocked new jobs forever.
- Stage skip/resume semantics identical to Python (`skip <stage> (already done)`, `--from-stage`).

### 6.4 Stages

Stage names and order stay `ingest, asr, normalize, select, render, package` (the UI stepper depends on them). The hook voice is generated inside `render`.

**1. ingest**
- URL → `yt-dlp --no-playlist -f "bv*[height<=1080][vcodec^=avc1]+ba[ext=m4a]/bv*[height<=1080]+ba/b[height<=1080]/b" --merge-output-format mp4 [--cookies F] -o source.mp4`. Prefers H.264 ≤1080p (AV1/VP9 4K decode is very slow on CPU). Detect "Sign in to confirm you're not a bot" → `media_error` with hint.
- Local file → **no copy, no transcode**; store absolute path. (Python re-encoded the whole file with libx264 CRF 18 — the biggest CPU waste.)
- `ffprobe` → duration, width, height, fps, codecs; write `duration_s` (Python never measured it in real mode). `vertical = width/height ≤ 0.6`.
- Audio: `ffmpeg -vn -ac 1 -ar 16000 -c:a libopus -b:a 32k audio.ogg`.

**2. asr** — `Provider` interface: `Transcribe(ctx, audioPath, lang) → []Word, []SpeakerTurn, langDetected`.
- Uploads are **streamed from disk** (`io.Pipe` + `mime/multipart`), never read whole into RAM.
- **Chunking** when audio exceeds the provider limit: Fish ≤ 55 min/chunk (API cap 60 min), Groq ≤ 20 min/chunk (25 MB free-tier cap). Chunks overlap by 3 s; each chunk's timestamps get the chunk offset; dedupe rule: from chunk *i* keep words whose start < boundary *i*, from chunk *i+1* keep words with start ≥ boundary *i*. Chunks cut with `ffmpeg -ss/-t` re-encode (audio, cheap).
- **Fish** (`POST https://api.fish.audio/v1/asr`, multipart): fields `audio`, `language` (if set), `ignore_timestamps=false`, `tag_audio_events=false`; header **`model: transcribe-1-pro`** (`transcribe-1` retires 2026-12-31; a wrong/missing header silently falls back, so it is set explicitly and logged). Response `segments` are ~word-level `{text,start,end}`; strip `<|speaker:N|>` markers from text; keep `speaker_turns` to label words by time overlap.
- **Groq** (`POST https://api.groq.com/openai/v1/audio/transcriptions`): `model=whisper-large-v3-turbo`, `response_format=verbose_json`, `timestamp_granularities[]=word` and `segment`, `language` if set.
- Retries: 3× exponential backoff with jitter on 429 / 5xx / network timeouts (Fish 429 has no Retry-After). Any other non-2xx → `provider_error` with ≤300-char body snippet. Invalid JSON → `provider_error`. Zero words → `no_speech`. Raw responses saved to `asr_raw/`.
- HTTP timeout per request: 10 min.

**3. normalize** — words → sentences (needed because Fish returns words, not sentences):
- Break a sentence at `.?!…` ending a word, **or** a gap ≥ 0.7 s between words, **or** 20 words / 8 s max.
- Output `transcript.json`: `[{start, end, text, speaker?, words:[{word,start,end}]}]` — the same shape `ai-clipper` used (UI renders it).

**4. select** — DeepSeek
- `POST https://api.deepseek.com/chat/completions`, model env `DEEPSEEK_MODEL` default **`deepseek-flash`** (the Python default `deepseek-chat` is no longer documented), `thinking: {type: "disabled"}` (thinking is on by default now), `response_format: {type: "json_object"}`, `temperature 0.3`, `max_tokens 4000`.
- Prompt = the `ai-clipper` contract, plus: includes the word "json" and a JSON example (DeepSeek requirement), `target ≈ --target-len s`, `write title/hook/caption/hashtags in <lang>`. Transcript lines: `[HH:MM:SS.mmm] (S1) sentence` (speaker tag when known).
- Blank or non-JSON content → retry up to 2× then `provider_error`.
- **Validation** (in code, never trusted from the LLM): parse timestamps; clamp to `[0, duration]`; snap start to the nearest sentence start and end to the nearest sentence end; pad 0.2 s; drop clips < 15 s or > 180 s; on overlap > 30 % keep the higher score; sort by score desc; cap `--max-clips`. Zero valid clips → `provider_error` ("no usable clips").

**5. render** — sequential, one clip at a time.
- **Hook voice (if enabled)**: Fish TTS `POST https://api.fish.audio/v1/tts`, JSON `{text: hook, reference_id: voice?, format: "mp3", mp3_bitrate: 128, normalize: true}`, header `model: s2.1-pro` (env `FISH_TTS_MODEL`). Response body is chunked audio → `clips/NN_hook.mp3` (cached; resume never re-pays). `ffprobe` its duration `d`.
- Hook window `W = max(3.0, d + 0.4)`. The ASS hook line runs `0 → W`.
- Video: `crop='trunc(min(iw,ih*9/16)/2)*2':ih:(iw-min(iw,ih*9/16))/2:0,scale=1080:1920,fps=30,ass=NN.ass:fontsdir=<bundled>` (vertical sources: scale + pad instead of crop; the Python crop broke on narrow sources).
- Audio with voice: original × 0.2 for `[0, W−0.15]`, ramp back to 1.0 by `W`; voice delayed 150 ms; `amix normalize=0 duration=first`. Without voice: original audio unchanged.
- Encode: `-c:v libx264 -preset veryfast -crf 21 -threads 2 -pix_fmt yuv420p -c:a aac -b:a 128k -movflags +faststart`. `-ss/-to` before `-i` (fast input seek).
- Captions: port `_build_ass` exactly (8 templates, effect mapping, sentence-safe cue chunking, uppercase, words_per_cue, emoji prefix). Fonts are mapped to bundled open fonts at ASS-generation time (template JSON unchanged): Arial/Helvetica/Trebuchet MS → Liberation Sans, Courier New → Liberation Mono, Impact → Anton. Fonts are embedded in the binary and extracted to a cache dir on first use.
- Poster: frame at 1.0 s of the **rendered** clip (1080×1920). SRT: sentence-level, clip-relative.
- `progress` updated per clip.

**6. package** — `metadata.json` exactly as `ai-clipper` (`job_id, source, duration_s, clips:[id,start,end,duration,duration_s,virality_score,score,caption_template,title,hook,caption,hashtags,filename,srt]`) + additive `hook_voice`, `poster`. Final manifest `status: done`.

### 6.5 Resource budget (2 vCPU / 8 GB)

- One job at a time (busy guard, exit 6 / HTTP 409).
- ffmpeg always `-threads 2`, and on Linux started with **nice 10** so the agent stays responsive during renders.
- No whole-file reads anywhere (uploads streamed, files served with `http.ServeContent`).
- Target peak RSS for the whole job < 1.5 GB (libx264 1080×1920 veryfast is the peak). Measured, not assumed — see §8.

### 6.6 Background execution

- `start` validates input, creates the job dir + manifest (`queued`), then re-executes itself as `new-clipper run --job-id <id> <stored options>` detached (Linux `Setsid`; Windows `DETACHED_PROCESS|CREATE_NEW_PROCESS_GROUP`), stdout+stderr → `run.log`. Returns immediately.
- `wait` polls the manifest every 2 s; exit 7 on timeout, so the agent can call it again.
- The worker survives the agent's tool call ending.

### 6.7 Web UI (`serve`)

- Default bind **127.0.0.1:8765** (Python bound all interfaces). View from outside with an SSH tunnel.
- Endpoints identical to `server.py`: `GET /api/jobs`, `GET /api/jobs/<id>`, `GET /api/jobs/<id>/srt/<clip_id>`, `GET /api/caption-templates`, `POST /api/jobs` (body `{url_or_path, language, target_len_s, max_clips, mode}`; spawns the same detached worker as `start`; 409 when busy; 400 on empty/NUL/newline input), static `/`, `/job.html`, `/static/*`, and `/work/<job>/...` for clip files.
- Clip files served with Range support (video seeking works); paths confined with `os.Root` (no traversal).
- Static files and `caption-templates.json` are embedded; the render stage reads the same embedded templates.

### 6.8 Configuration

`.env` lookup: current dir, then next to the binary. Real env wins. Keys: `FISH_API_KEY`, `GROQ_API_KEY`, `DEEPSEEK_API_KEY`, `FISH_VOICE_ID`, `FISH_TTS_MODEL` (s2.1-pro), `FISH_ASR_MODEL` (transcribe-1-pro), `DEEPSEEK_MODEL` (deepseek-flash), `CLIPPER_WORK_DIR`, `YTDLP_COOKIES`, `PORT`. A key is only required when its provider is used (fail fast at job start with `config` error naming the key).

### 6.9 Fake mode

Same as `ai-clipper`: synthesize a 150 s 1280×720 30 fps `testsrc2` + sine source; built-in deterministic word-level transcript (the same 16 data-engineering sentences); real normalize; 3 fixed clips (35 s / 41 s / 55 s, scores 88/72/45); real render + package. Hook voice in fake mode = a 2 s synthesized tone, on by default (`--hook-voice off` disables it), so the ducking/mixing path is always exercised. No network calls at all.

### 6.10 Agent skill (`SKILL.md`)

Frontmatter `name: new-clipper`, `description: Turn a long video (YouTube URL or file) into 9:16 shorts with captions and a voiced hook`. Body: when to use; prerequisites (`new-clipper doctor`); the `start` → `wait` loop for anything over a few minutes; reading the result JSON; what each exit code means and what to do (retry on `retryable`, `--cookies` or local file on YouTube block, `--asr groq` if Fish is down); cost guidance (Fish ASR ≈ $0.36/h, Groq ≈ $0.036/h, DeepSeek ≈ $0.005/h, hook TTS negligible); disk hygiene (`clean --done`). Written for Hermes/Muse skill loaders (plain Markdown + YAML frontmatter).

## 7. Python behaviours deliberately NOT carried over

1. `resume` always ran in fake mode → `resume` replays stored options.
2. `--target-len` never reached the LLM → in the prompt.
3. Real-mode `duration_s` stayed 0 → measured by ffprobe.
4. No ASR chunking (failed beyond ~25 MB audio) → chunking per provider.
5. Full re-encode of local sources; best-quality downloads → none / ≤1080p H.264.
6. Whole-file reads in upload and static serving; no Range → streaming.
7. Server bound to all interfaces → 127.0.0.1.
8. Crashed worker = busy forever → heartbeat + stale detection.
9. Non-atomic manifest writes → temp + rename.
10. Crop formula broke on vertical/narrow sources → min() crop / pad.
11. LLM clip times trusted as-is → clamp, snap, overlap and duration checks.
12. `deepseek-chat` default, thinking unspecified → `deepseek-flash`, thinking disabled.
13. Fonts assumed from the OS (Arial etc. missing on Ubuntu) → bundled open fonts.

## 8. Testing & acceptance

- **Unit (`go test ./...`)**: timestamp parse/format, SRT, ASS builder per effect (golden files ported from the Python output), sentence-safe chunking, normalize rules, chunk offset + overlap dedupe, LLM validation (clamp/snap/overlap/duration), manifest stale detection, exit-code mapping.
- **Provider clients** against `httptest` fakes: success, 401, 429→retry→success, 5xx exhausted, invalid JSON, empty transcript, DeepSeek blank content, Fish TTS chunked body. Plus one assertion that Fish requests carry the `model` header.
- **Fake e2e** (Windows dev box and Linux): `new-clipper run --fake demo2` → 3 mp4 at 1080×1920, h264/aac, durations in [20,59]; posters 1080×1920; `.ass` cues never span `.?!`; re-run prints 6× `skip`; `--template bold-pop` yields a different `.ass` style line; hook-voice fake path produces a mixed audio track.
- **VM simulation**: run the fake e2e in `docker run --cpus 2 --memory 8g ubuntu:24.04` with the cross-compiled binary + `scripts/setup-vm.sh`; record wall time and peak memory. Pass bar: completes, peak RSS < 1.5 GB.
- **API compatibility**: a Go test that ports `verify.py`'s 8 criteria against `serve` with the `work/demo-job` fixture; also run the original `ai-clipper/verify.py` and the Node UI checks against the Go server once as evidence.
- **Real mode**: one short real run per provider only if keys are present in `.env`; otherwise reported as `NOT RUN (no keys)`, never faked.

## 9. Cost per hour of source (for SKILL.md and README)

Fish ASR $0.36 · Groq ASR $0.036 · DeepSeek flash ≈ $0.003–0.006 · Fish TTS hooks ≈ $0.0001 (10 hooks × ~40 bytes at $15/M bytes). Default (Fish) ≈ **$0.37/h**; with `--asr groq` ≈ **$0.04/h**.

## 10. Left to the builder

- Exact ducking curve/levels and voice delay (start from §6.4 values; tune by ear on the fake tone).
- Whether libass renders the 🔥 prefix with the bundled fonts on Ubuntu; if it renders as a box, drop the emoji in the burned captions only (UI preview keeps it).
- Fish TTS behaviour when `reference_id` is omitted (undocumented): if Fish rejects it, require `FISH_VOICE_ID` when the hook voice is on and say so in `doctor` and the error hint.
- Whether Fish word segments carry punctuation (affects normalize; the gap rule covers both cases).
- Whether the Node UI check scripts can target an already-running server; if not, skip them and rely on the ported `verify.py` test.
- Picking specific OFL font files (Liberation Sans/Mono, Anton or equivalents) and keeping their licence files.

## 11. Deployment

- Build: `scripts/build.ps1` / `build.sh` → `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/new-clipper-linux-amd64 ./cmd/new-clipper`.
- VM setup (`scripts/setup-vm.sh`): if `sudo apt-get` works → `apt-get install -y ffmpeg`; else download a static ffmpeg build into `~/.local/bin`. yt-dlp: standalone binary from its GitHub releases into `~/.local/bin` (`yt-dlp -U` to update). Then `new-clipper doctor`.
- The repo is created locally at `Documents/new-clipper` with its own git history; `ai-clipper` is not modified.
