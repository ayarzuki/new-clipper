# new-clipper

Long video (YouTube URL or file) → ready-to-post 9:16 shorts for Reels, TikTok and Shorts. Each clip has burned captions, a voiced hook, and title/caption/hashtags.

`new-clipper` is a Go rewrite of `ai-clipper` built for a small agent VM: **2 vCPU, 8 GB RAM, no GPU** (Ubuntu 24.04). It ships as one static binary, and an AI agent (Muse, Hermes) drives it from the command line. See [`SKILL.md`](SKILL.md) for the agent instructions.

```
ingest ─▶ asr ─▶ normalize ─▶ select ─▶ render ─▶ package
yt-dlp    Fish,   words →     DeepSeek   ffmpeg     metadata.json
ffprobe   Groq    sentences   + strict   9:16 + ASS
          or local            checks     + Fish hook voice
          Whisper
```

## Install on the VM

```bash
bash scripts/setup-vm.sh                    # ffmpeg + yt-dlp + whisper-cli (apt if sudo works, else static builds in ~/.local/bin)
cp dist/new-clipper-linux-amd64 ~/.local/bin/new-clipper
cp .env.example ~/.local/bin/.env           # then fill in the keys
new-clipper doctor
```

Build the binaries on any machine with Go 1.26: `bash scripts/build.sh` (or `scripts\build.ps1` on Windows). This writes `dist/new-clipper-linux-amd64` and a native binary.

## Use

```bash
new-clipper run <url|file> [--asr auto|fish|groq|local] [--lang id] [--template bold-pop] [--max-clips 10]
new-clipper start <url|file> [same flags]   # background; then:
new-clipper wait <job_id> --timeout 300s    # exit 7 = still running, call again
new-clipper status <job_id> | list | resume <job_id> | clean --done | templates | doctor | version
new-clipper run --fake demo                 # offline test, no keys
```

Streams with a facecam are detected automatically (a face that stays in one place across the video, found with the pure-Go `pigo` detector). Their clips use a split layout: gameplay 1080×1080 on top, facecam 1080×840 below, captions on the seam. Within each clip the facecam crop follows the face: it is sampled every second, smoothed, and small moves are ignored, so the crop pans gently instead of jittering. A clip in which the face is absent falls back to the center crop. Use `--layout center` to turn this off, or `--facecam x,y,w,h` to set the box by hand.

Captions are made from the transcript: the ASR gives every word with its time, words are grouped into sentences, and each clip gets an ASS subtitle file (3 words per line, the spoken word highlighted) that ffmpeg burns in, plus a plain `.srt`. A stream has one audio track for both the streamer's microphone and the game, so the ASR also hears game characters. For streams (`--captions auto` with the split layout, or `--captions streamer`) DeepSeek reads each clip's lines once and drops the ones that are not the streamer; the answer is cached in `clips/NN.speech.json`. `--captions all` keeps everything.

Local Whisper through ffmpeg's `whisper` filter only times whole phrases, so its words are spread evenly across each phrase and the highlight drifts from the voice (measured: 0.35 s typical, several seconds in places). When a job is transcribed locally and `FISH_API_KEY` (or `GROQ_API_KEY`) is set, each clip's own audio (the clip plus 1 s either side) is transcribed again in the cloud for word timings before its captions are made: about $0.005 per 45 s clip on Fish. The words are cached in `clips/NN.words.json`. If that call fails, the clip keeps the local timing and the job gets a warning.

Each command prints one JSON object on stdout. Exit codes: 0 ok, 1 internal, 2 bad input, 3 config, 4 provider, 5 media, 6 busy, 7 still running, 8 no speech.

## Web UI

`new-clipper serve` serves the original ai-clipper dashboard on `127.0.0.1:8765`. From your machine, open it with `ssh -L 8765:127.0.0.1:8765 <vm>`.

## Why it fits a 2 vCPU / 8 GB VM

- Local files are never copied or re-encoded. Downloads are capped at H.264 ≤1080p, because AV1/VP9 4K is very slow to decode on a CPU.
- Uploads to the APIs stream from disk with a known length, and clip files are served with Range support. Nothing is read whole into memory.
- ffmpeg is limited to 2 threads (`-preset veryfast`) and runs at nice 10, so the agent stays responsive. Only one job runs at a time.
- Workers keep a heartbeat. A crashed job is marked failed instead of blocking the queue.

## Cost per hour of source video

Only `DEEPSEEK_API_KEY` is required. Without a Fish or Groq key, transcription runs locally with Whisper (whisper.cpp): free, but CPU-heavy. Expect roughly real time or slower on 2 vCPU. On machines whose ffmpeg has the `whisper` filter (ffmpeg 8 builds such as gyan.dev on Windows) it uses that filter, and a GPU if present. Otherwise it uses `whisper-cli`, which `setup-vm.sh` installs. The model (`WHISPER_MODEL`, default `small-q5_1`, about 190 MB) downloads into `models/` on first use.

| | Fish ASR | Groq ASR |
|---|---|---|
| Transcription | $0.36 | $0.036 |
| DeepSeek `deepseek-flash` clip selection | ~$0.005 | ~$0.005 |
| Fish TTS hooks (10 × ~40 bytes at $15/M bytes) | ~$0.0001 | ~$0.0001 |
| **Total** | **≈ $0.37** | **≈ $0.04** |

## Development

```bash
go test ./...            # unit + provider fakes + real-ffmpeg end-to-end (needs ffmpeg on PATH)
go test -short ./...     # skip the ffmpeg tests
python scripts/dev/gen_goldens.py ../ai-clipper .   # regenerate the caption parity goldens
```

Caption output is checked byte-for-byte against the Python reference for all 8 templates. Design and plan: `docs/superpowers/`.

Fonts: Liberation Sans/Mono (SIL OFL 1.1) and Anton (SIL OFL 1.1) are bundled; their licences are in `internal/fonts/files/`.
