---
name: new-clipper
description: Turn a long video (YouTube URL or file) into 9:16 shorts with captions and a voiced hook. Use when asked to clip, cut or make shorts/reels/TikToks from a video.
---

# new-clipper

`new-clipper` cuts a long video into vertical 1080×1920 shorts. Each short gets burned karaoke captions, a ≤7-word hook on screen for the first ~3 s (read aloud by Fish Audio, with the original audio turned down underneath), and ready-to-post title, caption and hashtags.

Every command prints **one JSON object on stdout**. Progress goes to stderr. Read stdout, check the exit code, and ignore stderr unless you are debugging.

## Prerequisites

```bash
new-clipper doctor            # add --offline to skip the API reachability checks
```

`ok: true` means ffmpeg, ffprobe, libass, libx264 and libopus are present. Each `key:*` check shows `set` or `missing` (key values are never printed). If a required check fails, run `scripts/setup-vm.sh` from the repo.

Real runs need these keys in the environment or in a `.env` next to the binary:

| Key | Needed for |
|---|---|
| `DEEPSEEK_API_KEY` | **required**: choosing the clips |
| `FISH_API_KEY` | optional: cloud transcription (`--asr fish`) and the hook voice |
| `GROQ_API_KEY` | optional: cheap cloud transcription (`--asr groq`) |
| `FISH_VOICE_ID` | optional: which Fish voice reads the hook |

With only `DEEPSEEK_API_KEY`, transcription falls back to **local Whisper** on this machine (`--asr auto` picks Fish, then Groq, then local). Local Whisper is free but slow: plan on roughly real-time or slower on 2 vCPU, for example about 2 hours for a 2-hour video, before rendering starts. The first local run downloads the model once (`small-q5_1`, about 190 MB, into `models/`). Placeholder values copied from `.env.example` (such as `replace_me`) count as not set.

## Quick run (videos up to ~5 minutes)

```bash
new-clipper run "https://www.youtube.com/watch?v=VIDEO" --lang id --max-clips 5
new-clipper run /path/to/talk.mp4 --template bold-pop
```

The command blocks until the job is done, then prints the result.

## Long videos: start, then wait

On a 2 vCPU machine a 1-hour video takes 15–30 minutes, which is longer than most tool-call timeouts. Use the background mode:

```bash
new-clipper start "https://www.youtube.com/watch?v=VIDEO" --lang en
# -> {"ok":true,"job_id":"youtube-com-watch-v-vide-20261122-101500","status":"queued",...}

new-clipper wait youtube-com-watch-v-vide-20261122-101500 --timeout 300s
```

Call `wait` again for as long as it exits with **7** (`still_running`). Its JSON includes `stages` and `progress` (for example `{"stage":"render","done":3,"total":10}`) so you can report progress. Exit 0 means done, and the JSON is the full result. `new-clipper status <job_id>` returns the same information without waiting.

The worker keeps running after your tool call ends. Only one job runs at a time.

## Reading the result

```json
{"ok":true,"job_id":"...","status":"done","duration_s":3612.4,
 "clips":[{"id":1,"file":"/abs/work/<job>/clips/01_slug.mp4","srt":"/abs/.../01.srt","poster":"/abs/.../01_poster.jpg",
           "start":812.3,"end":856.9,"duration_s":44.6,"title":"...","hook":"...","caption":"...",
           "hashtags":["#..."],"virality_score":88,"reason":"..."}],
 "usage":{"asr_audio_s":3612.4,"llm_input_tokens":14210,"llm_output_tokens":2380,"tts_bytes":412},
 "warnings":[]}
```

- Clips are sorted by `virality_score`, highest first. `file` is the finished MP4, ready to upload.
- `caption` plus `hashtags` is the post text.
- Always read `warnings`, for example `hook voice off: FISH_API_KEY not set`.

## Exit codes and what to do

| Exit | `error.code` | Meaning | What to do |
|---|---|---|---|
| 0 | — | success | use the JSON |
| 1 | `internal` | unexpected bug | report `error.message`; `resume <job_id>` once |
| 2 | `bad_input` | bad flag, missing file, unknown job | fix the arguments |
| 3 | `config` | missing key or tool | set the key named in `error.message`, or run `doctor` |
| 4 | `provider_error` | Fish/Groq/DeepSeek failed | if `retryable` is true, `resume <job_id>` later; on Fish ASR trouble start a new job with `--asr groq` or `--asr local` |
| 5 | `media_error` | download or ffmpeg failed | read `error.hint`; see "YouTube blocked" below |
| 6 | `busy` | another job is running | `wait <error.job_id>`, then retry |
| 7 | `still_running` | `wait` timed out; the job continues | call `wait` again |
| 8 | `no_speech` | no speech in the video | tell the user; nothing to clip |

`error.retryable` and `error.hint` are set whenever there is something useful to add.

## Resuming

Every finished stage is saved. After a job has **failed**, run:

```bash
new-clipper resume <job_id> --detach             # background, like start; then use wait
new-clipper resume <job_id>                      # foreground, for short jobs
new-clipper resume <job_id> --from-stage render  # redo from a stage: ingest|asr|normalize|select|render|package
```

`resume` reuses the job's original options. Already-paid API work is not repeated: the transcript, the clip choice, and any hook audio whose text is unchanged.

Resuming (or starting) a job that is still queued or running returns exit 6 `busy`. Use `wait` for that job instead; never start a second copy.

## YouTube blocked

Cloud servers often get `Sign in to confirm you're not a bot`. Fix it with either:
- `--cookies /path/to/cookies.txt` (Netscape format, exported from a logged-in browser), or
- downloading the video elsewhere and passing the file path.

## Options

| Flag | Default | Notes |
|---|---|---|
| `--asr auto\|fish\|groq\|local` | `auto` | auto = Fish if its key is set, else Groq, else local Whisper. Fish ≈ $0.36 per audio hour, Groq ≈ $0.036, local $0 but CPU-heavy. With `local` and a Fish (or Groq) key, each clip's audio is also sent to that provider for word-timed captions (≈ $0.005 per clip on Fish) |
| `--lang <code>` | auto | e.g. `id`, `en`; also the language of title/hook/caption |
| `--template <id>` | `karaoke-classic` | `new-clipper templates` lists all 8 |
| `--layout auto\|split\|center` | `auto` | auto: if the video has a streamer facecam (a face that stays in one place), clips show the gameplay on top and the facecam below with captions on the seam; otherwise a center crop. The facecam crop follows the streamer's face within each clip (sampled every second, smoothed, small moves ignored); a clip where the face is absent uses the center crop |
| `--facecam x,y,w,h` | detected | manual facecam box in source pixels or fractions (e.g. `0.73,0.63,0.27,0.37`); forces the split layout |
| `--captions auto\|streamer\|all` | `auto` | streamer: captions show only the streamer's voice; DeepSeek labels each clip's lines and drops game characters, cutscenes and videos (one small call per clip). auto = streamer for split-layout streams, all otherwise. Also accepted by `resume` |
| `--target-len <s>` | 45 | preferred clip length |
| `--max-clips <n>` | 10 | how many clips to make (1–50), spread across the whole video. Change it on a finished job with `resume <job_id> --from-stage select --max-clips 20 --detach` (re-picks clips from the saved transcript, no re-transcription) |
| `--hook-voice auto\|on\|off` | `auto` | auto = on when `FISH_API_KEY` is set |
| `--voice <id>` | `FISH_VOICE_ID` | Fish voice model id |
| `--job-id <id>` | generated | |
| `--work-dir <dir>` | `./work` | or `CLIPPER_WORK_DIR` |

## Cost per hour of source video

With Fish transcription ≈ $0.37. With Groq ≈ $0.04. With local Whisper (DeepSeek key only) ≈ $0.005, the DeepSeek clip selection; it costs CPU time instead. Hook voices are negligible.

## Disk

Each job keeps its downloaded source and audio for resuming. After you have delivered the clips:

```bash
new-clipper clean --done      # frees source + audio of finished jobs; clips stay; never touches your own input files
new-clipper list              # all jobs
```

## Testing without keys

```bash
new-clipper run --fake demo   # offline: synthetic 150 s video, 3 clips, real ffmpeg
```

## Web UI (optional, for humans)

```bash
new-clipper serve             # http://127.0.0.1:8765 on the VM only
```

From your own machine, open it with `ssh -L 8765:127.0.0.1:8765 <vm>` and browse to http://127.0.0.1:8765.
