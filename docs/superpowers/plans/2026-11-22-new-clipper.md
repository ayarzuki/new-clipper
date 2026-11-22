# new-clipper Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A single Go binary that turns a long video into 9:16 captioned shorts with a voiced hook. An agent drives it from the command line on a 2 vCPU / 8 GB VM with no GPU.

**Architecture:** A stdlib-only Go CLI orchestrates ffmpeg, ffprobe and yt-dlp subprocesses and calls the Fish/Groq/DeepSeek HTTP APIs. Each job lives in `work/<job_id>/` with a manifest-driven, resumable six-stage pipeline. `serve` exposes the unchanged `ai-clipper` web UI and API.

**Tech Stack:** Go 1.26 (stdlib only), ffmpeg/ffprobe (libass, libx264, libopus), yt-dlp, Fish Audio (ASR + TTS), Groq Whisper, DeepSeek.

**Spec:** `docs/superpowers/specs/2026-11-22-new-clipper-design.md` (read it before every task).

**Reference implementation (read-only):** `../ai-clipper/` (`clipper.py`, `server.py`, `static/`, `work/demo-job/`, `check-*.js`, `verify.py`).

## Global Constraints

- Module `github.com/ayarzuki/new-clipper`, `go 1.26`. **No third-party modules.**
- Ship target is `linux/amd64` with `CGO_ENABLED=0`. Must also build and pass tests on Windows 11 (the dev box).
- Stage names and order are exactly `ingest, asr, normalize, select, render, package`.
- CLI: **one JSON object on stdout**, human progress on **stderr**. Exit codes: 0 ok · 1 `internal` · 2 `bad_input` · 3 `config` · 4 `provider_error` · 5 `media_error` · 6 `busy` · 7 `still_running` · 8 `no_speech`.
- Env names: `FISH_API_KEY`, `GROQ_API_KEY`, `DEEPSEEK_API_KEY`, `FISH_VOICE_ID`, `FISH_TTS_MODEL` (default `s2.1-pro`), `FISH_ASR_MODEL` (default `transcribe-1-pro`), `DEEPSEEK_MODEL` (default `deepseek-flash`), `CLIPPER_WORK_DIR` (default `./work`), `YTDLP_COOKIES`, `PORT` (default 8765).
- Provider HTTP: 4 attempts total (3 retries) with exponential backoff and jitter on 429, 5xx and network timeouts. 10-minute request timeout. Error body snippets ≤ 300 chars.
- ffmpeg: always `-hide_banner -nostdin -y -loglevel error -threads 2`. On Linux, start it with `nice -n 10` when `nice` is on PATH. Only one job runs at a time.
- Clip encode: `-c:v libx264 -preset veryfast -crf 21 -pix_fmt yuv420p -c:a aac -b:a 128k -movflags +faststart`, 1080×1920, 30 fps.
- Uploads are streamed from disk and files are served with Range support. Media files are never read whole into memory.
- `serve` binds to `127.0.0.1:8765` by default. Files in `internal/web/static/` are byte-identical copies of `../ai-clipper/static/`. API responses only ever gain additive fields.
- Python's `round()` is round-half-even, so the Go ports use `math.RoundToEven` for `int(round(x))`, and `strconv.FormatFloat(x,'f',2,64)` → `ParseFloat` for `round(x, 2)`.
- Every commit message ends with these two trailer lines:
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`
  `Claude-Session: https://claude.ai/code/session_01MgGnbZEFP1M5W65ytjDcLU`
- Line endings are LF (`.gitattributes` already in the repo). Commits use the repo-local identity `ayarzuki`.

## Review Focus

1. **Hook or caption text from the LLM that contains ASS control characters** (`{`, `}`, `\`, newlines), e.g. `Rule {1}\N now`, must render as literal text. It must never inject override tags or break the `.ass` file. Pinned by `TestBuildASSSanitizesText` in Task 3.
2. **LLM returning timestamps as numbers, as `MM:SS`, or past the video end**, plus scores given as strings. These must be accepted and clamped, not cause a JSON decode failure. Pinned by `TestRawClipFlexibleJSON` and `TestValidateClampsAndSnaps` in Task 7.
3. **A source with no audio track** (screen recording). The job must fail fast with `no_speech` and never call a paid provider. Pinned by `TestASRStageNoAudioIsNoSpeech` in Task 10.
4. **A worker killed mid-render, then resumed.** Partial MP4s must never count as finished, and already-paid hook voice files must be reused without calling TTS again. Pinned by `TestRenderReusesCachedHookVoice` and the `.tmp.mp4` rename in Task 10.
5. **Two `start` calls racing** (an agent retrying). Exactly one job may become active and the other gets `busy`. Pinned by `TestAcquireSlotConcurrent` in Task 4.

---

### Task 1: Module skeleton, errors, timecodes, naming, config

**Files:**
- Create: `go.mod`, `cmd/new-clipper/main.go`, `internal/apperr/apperr.go`, `internal/timecode/timecode.go`, `internal/naming/naming.go`, `internal/config/config.go`
- Test: `internal/apperr/apperr_test.go`, `internal/timecode/timecode_test.go`, `internal/naming/naming_test.go`, `internal/config/config_test.go`

**Interfaces:**
- Produces:
  - `apperr.Code` (string) constants: `Internal="internal"`, `BadInput="bad_input"`, `Config="config"`, `Provider="provider_error"`, `Media="media_error"`, `Busy="busy"`, `StillRunning="still_running"`, `NoSpeech="no_speech"`.
  - `type apperr.Error struct { Code Code \`json:"code"\`; Provider string \`json:"provider,omitempty"\`; Stage string \`json:"stage,omitempty"\`; HTTPStatus int \`json:"http_status,omitempty"\`; Message string \`json:"message"\`; Retryable bool \`json:"retryable"\`; Hint string \`json:"hint,omitempty"\`; JobID string \`json:"-"\`; Err error \`json:"-"\` }`, which implements `error` and `Unwrap`.
  - `apperr.New(code Code, format string, args ...any) *Error`
  - `apperr.HTTP(provider string, status int, body []byte) *Error`: message `"<provider> HTTP <status>: <snippet≤300>"`; `Retryable` true when status is 429 or ≥ 500.
  - `apperr.As(err error) *Error`: wraps a non-apperr error as `Internal`.
  - `apperr.ExitCode(err error) int`
  - `timecode.Parse(s string) float64` (port of `parse_timestamp`; accepts `HH:MM:SS.mmm`, `MM:SS`, seconds, comma decimals; returns 0 when invalid)
  - `timecode.SRT(sec float64) string` → `HH:MM:SS,mmm`
  - `timecode.ASS(sec float64) string` → `H:MM:SS.cc`
  - `timecode.Clock(sec float64) string` → `HH:MM:SS.mmm`
  - `timecode.Round2(x float64) float64`
  - `naming.Slugify(title string) string` (port of `slugify`: `[^a-zA-Z0-9]+` → `_`, lowercase, trim `_`, max 40, fallback `clip`)
  - `naming.JobID(input string, now time.Time) string` (`server.py` rule: `[^a-zA-Z0-9]+` → `-`, trim, lowercase, first 24 chars re-trimmed, fallback `job`, then `-YYYYMMDD-HHMMSS` in local time)
  - `type config.Config struct { WorkDir, FishAPIKey, GroqAPIKey, DeepSeekAPIKey, FishVoiceID, FishTTSModel, FishASRModel, DeepSeekModel, YtdlpCookies string; Port int; FishBaseURL, GroqBaseURL, DeepSeekBaseURL string }`. The base URLs default to `https://api.fish.audio`, `https://api.groq.com`, `https://api.deepseek.com`.
  - `config.LoadDotEnv(paths ...string)`: sets only variables that are not already set. Skips `#` lines and strips surrounding quotes (port of `load_dotenv`).
  - `config.FromEnv() Config`
  - `main.Version = "dev"` (set via `-ldflags -X main.Version=...`)

- [ ] **Step 1: Write failing tests**

```go
func TestExitCodes(t *testing.T) { // table: nil→0, Internal→1, BadInput→2, Config→3, Provider→4, Media→5, Busy→6, StillRunning→7, NoSpeech→8, errors.New("x")→1
}
func TestHTTPErrorSnippetAndRetryable(t *testing.T) {
	e := apperr.HTTP("fish", 401, bytes.Repeat([]byte("a"), 1000))
	// e.Code==Provider, e.HTTPStatus==401, !e.Retryable, len(e.Message) <= len("fish HTTP 401: ")+300
	// apperr.HTTP("groq",429,nil).Retryable && apperr.HTTP("groq",503,nil).Retryable
}
func TestTimecode(t *testing.T) {
	// Parse("00:01:25.000")==85, Parse("01:05.5")==65.5, Parse("12,5")==12.5, Parse("bad")==0
	// SRT(3661.5)=="01:01:01,500", ASS(85.004)=="0:01:25.00", Clock(85)=="00:01:25.000", ASS(0.125)=="0:00:00.12" (half-even)
}
func TestNaming(t *testing.T) {
	// Slugify("The 3 rules of great data pipelines")=="the_3_rules_of_great_data_pipelines", Slugify("🔥!!")=="clip"
	// JobID("fake:mytest", time.Date(2026,11,22,10,15,0,0,time.Local))=="fake-mytest-20261122-101500"
	// JobID("https://www.youtube.com/watch?v=abc", t) has prefix "https-www-youtube-com-wa" (24 chars)
}
func TestLoadDotEnvDoesNotOverride(t *testing.T) // file `A=1\n#c\nB="two"\n` with A preset to "0" → A=="0", B=="two"
func TestFromEnvDefaults(t *testing.T)           // empty env → WorkDir "work", FishTTSModel "s2.1-pro", FishASRModel "transcribe-1-pro", DeepSeekModel "deepseek-flash", Port 8765
```

- [ ] **Step 2: Run `go test ./...`.** Expected: FAIL (packages missing).
- [ ] **Step 3: Implement the packages and `go.mod`.** `main.go` handles only `version`, printing `{"ok":true,"version":"dev"}` to stdout. The full CLI arrives in Task 11.
- [ ] **Step 4: Run `go test ./... && go vet ./...`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: module skeleton, error model, timecodes, config`.

---

### Task 2: Transcript model and normalization

**Files:**
- Create: `internal/transcript/transcript.go`
- Test: `internal/transcript/transcript_test.go`

**Interfaces:**
- Produces:
  - `type Word struct { Word string \`json:"word"\`; Start float64 \`json:"start"\`; End float64 \`json:"end"\`; Speaker string \`json:"speaker,omitempty"\` }`
  - `type Sentence struct { Start float64 \`json:"start"\`; End float64 \`json:"end"\`; Text string \`json:"text"\`; Speaker string \`json:"speaker,omitempty"\`; Words []Word \`json:"words"\` }`. This is the `transcript.json` element, the same shape as `ai-clipper`.
  - `type SpeakerTurn struct { Speaker string \`json:"speaker"\`; Start, End float64 }` (JSON `start`, `end`)
  - `Build(words []Word, hints []Sentence, turns []SpeakerTurn) []Sentence`
  - `Group(words []Word) []Sentence`
  - `AssignSpeakers(words []Word, turns []SpeakerTurn) []Word`

- [ ] **Step 1: Write failing tests**

```go
func TestGroupBreaksOnPunctuation(t *testing.T)  // "Hello there." "Next" → 2 sentences; also `end."` (quote after period) breaks
func TestGroupBreaksOnGap(t *testing.T)          // gap 0.7s between w2.End and w3.Start → break; gap 0.69 → no break
func TestGroupMaxWordsAndSeconds(t *testing.T)   // 25 evenly spaced words (0.2s each) → first sentence has 20 words; 10 words spanning 9s → break once span ≥ 8s
func TestBuildUsesHintsWhenPresent(t *testing.T) // hints with empty Words + flat words → each word attached to the hint whose [Start,End] holds its midpoint; Text from hint, trimmed; Start/End rounded via Round2
func TestBuildHintTextFallback(t *testing.T)     // hint Text "" → Text = words joined by " "
func TestAssignSpeakers(t *testing.T)            // turns [{speaker:0 0-5},{speaker:1 5-9}] → word 4.0-4.5 → "S0", word 6-7 → "S1"; sentence Speaker = majority of its words
```

- [ ] **Step 2: Run `go test ./internal/transcript/`.** Expected: FAIL.
- [ ] **Step 3: Implement.** Rules from spec §6.4.3: a sentence breaks when a word's text (trailing `"'”’)` trimmed) ends in one of `.?!…`, when the next word starts ≥ 0.7 s after this word ends, at 20 words, or when `last.End - first.Start ≥ 8.0`. `Build` uses the hints path when `len(hints) > 0`, otherwise `Group`. A word outside every hint goes to the last hint whose `Start ≤ word.Start`. Speaker labels map `"speaker:N"` → `"SN"`, and other values pass through unchanged.
- [ ] **Step 4: Run `go test ./internal/transcript/`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: transcript model, sentence grouping, speaker labels`.

---

### Task 3: Embedded web assets and captions (ASS/SRT) at parity with Python

**Files:**
- Create: `internal/web/web.go`, `internal/web/static/*` (copied byte-for-byte from `../ai-clipper/static/`), `internal/captions/templates.go`, `internal/captions/ass.go`, `internal/captions/srt.go`, `scripts/dev/gen_goldens.py`
- Test: `internal/captions/captions_test.go`, `internal/captions/testdata/ass/*.ass` (24 goldens), `internal/transcript/testdata/fake_transcript.json`

**Interfaces:**
- Consumes: `transcript.Sentence` and `transcript.Word` (Task 2), `timecode.ASS` and `timecode.SRT` (Task 1).
- Produces:
  - `web.Static embed.FS` (rooted so `static/index.html` resolves), `web.TemplatesJSON []byte` (`static/caption-templates.json`)
  - `type captions.ASSSpec struct` with JSON tags matching the template file: `fontname, fontsize(float64), bold, italic, primary_colour, secondary_colour, outline_colour, back_colour, outline(float64), shadow(float64), alignment(int), margin_v(int), effect, uppercase, words_per_cue(int), emoji`
  - `type captions.Template struct { ID, Name, SampleText, CSSClass string; ASS ASSSpec }` (JSON `id,name,sample_text,css_class,ass`)
  - `captions.LoadTemplates(data []byte) ([]Template, error)`
  - `captions.Find(ts []Template, id string) Template`: returns the Python `load_template_config` fallback (karaoke-classic spec values from `clipper.py:144-155`) when `id` is unknown.
  - `type captions.ASSInput struct { Hook string; ClipStart, ClipEnd float64; Sentences []transcript.Sentence; Template Template; HookWindow float64; FontMap func(string) string }` (a nil `FontMap` means identity)
  - `captions.BuildASS(in ASSInput) string`
  - `captions.BuildSRT(sentences []transcript.Sentence, clipStart, clipEnd float64) string` (port of `server.py` `generate_srt`, including the `rel_end ≤ rel_start → +1.0` guard and the `[No dialogue]` fallback)
  - `captions.MapFont(name string) string`: `Arial`, `Helvetica`, `Trebuchet MS` and unknown names → `Liberation Sans`; `Courier New` → `Liberation Mono`; `Impact` → `Anton`

- [ ] **Step 1: Generate goldens from the Python reference.** `scripts/dev/gen_goldens.py <ai-clipper-dir> <new-clipper-dir>` does the following:
  1. Imports `clipper` from the given directory and sets `clipper.WORK_DIR` to a temp dir.
  2. Builds `ClipperPipeline("golden", "golden", fake=True)` and calls `_run_asr()`, `_run_normalize()` and `_run_select()`.
  3. Copies the resulting `transcript.json` to `internal/transcript/testdata/fake_transcript.json` (used here and by Task 5) and `segments.json` to `internal/captions/testdata/fake_clips.json` (used here and by Task 7).
  4. For each of the 8 template ids × 3 fake clips, writes `_build_ass(clip, transcript, load_template_config(id))` to `internal/captions/testdata/ass/<tpl>_<clip_id>.ass` with `newline=""`.
  
  Run: `python scripts/dev/gen_goldens.py ../ai-clipper .`. Expected: 24 `.ass` files plus 2 JSON files.
- [ ] **Step 2: Write failing tests**

```go
func TestTemplatesEmbedded(t *testing.T)   // 8 templates, ids exactly [bold-pop karaoke-classic neon-glow minimal-clean hype-emoji typewriter boxed-news gradient-influencer], every MarginV==520
func TestFindFallback(t *testing.T)        // Find(ts,"nope").ID=="karaoke-classic", ASS.Fontsize==108
func TestBuildASSMatchesPython(t *testing.T) // for all 24 goldens: clip from testdata/fake_clips.json; BuildASS({Hook: clip.hook, ClipStart: clip.start_s, ClipEnd: clip.end_s, Sentences: ../../transcript/testdata/fake_transcript.json, Template, HookWindow: 3.0}) == golden byte-for-byte
func TestBuildASSFontMapAndHookWindow(t *testing.T) // FontMap: MapFont → Default style line contains ",Liberation Sans," and Hook style "Hook,Liberation Sans,84"; HookWindow 4.25 → hook Dialogue "0:00:00.00,0:00:04.25"
func TestBuildASSSanitizesText(t *testing.T) // Hook "Rule {1}\\N now\nok" → hook Dialogue text contains "Rule (1)/N now ok" and no '{' after the leading override tag
func TestBuildASSSentenceSafeCues(t *testing.T) // every Default Dialogue of karaoke goldens, after stripping {...} tags, contains no ". ", "? ", "! "
func TestBuildSRTDemoClip(t *testing.T)    // sentences from ../ai-clipper/work/demo-job/transcript.json copied into testdata; BuildSRT(clip1 start,end) has prefix "1\n00:00:00"; no overlap → "1\n00:00:00,000 --> ...\n[No dialogue]\n"
```

- [ ] **Step 3: Run `go test ./internal/captions/ ./internal/transcript/`.** Expected: FAIL.
- [ ] **Step 4: Implement.** Port `_build_ass` (`clipper.py:612-726`) line by line, keeping the header text, effect mapping, `max(10, int(dur*100))` for `\k`, the sentence-end regex `[.?!]["']?$`, and the emoji prefix on cue 0. Use `math.RoundToEven` where Python uses `round()`. Format numbers the way Python's `str()` does: ints as `108`, floats with `strconv.FormatFloat(v,'f',-1,64)`. Text sanitization applies to the hook and every word: `{`→`(`, `}`→`)`, `\`→`/`, CR/LF → space. The goldens contain none of these characters, so parity holds. `web.go` uses `//go:embed static`.
- [ ] **Step 5: Run `go test ./internal/...`.** Expected: PASS, including all 24 golden comparisons.
- [ ] **Step 6: Commit** `feat: embed UI assets; ASS/SRT caption builders at parity with ai-clipper`.

---

### Task 4: Job workspace, manifest, active slot, stale detection

**Files:**
- Create: `internal/job/manifest.go`, `internal/job/job.go`, `internal/job/slot.go`
- Test: `internal/job/job_test.go`, `internal/job/testdata/demo-job/manifest.json` (copied from `../ai-clipper/work/demo-job/`)

**Interfaces:**
- Consumes: `apperr` (Task 1).
- Produces:
  - `var job.Stages = []string{"ingest","asr","normalize","select","render","package"}`
  - `type job.Options struct { Input string; Fake bool; ASR string; Lang string; Template string; TargetLen int; MaxClips int; HookVoice string; VoiceID string; Cookies string }` with snake_case JSON tags (`target_len`, `max_clips`, `hook_voice`, `voice_id`)
  - `type job.Progress struct { Stage string; Done, Total int }`
  - `type job.Usage struct { ASRAudioS float64 \`json:"asr_audio_s"\`; LLMInputTokens int \`json:"llm_input_tokens"\`; LLMOutputTokens int \`json:"llm_output_tokens"\`; TTSBytes int \`json:"tts_bytes"\` }`
  - `type job.Manifest struct`: `job_id, source, source_path, status, clip_count, created, target_len_s, duration_s, stages(map[string]string), error(string, omitempty), error_info(*apperr.Error), options, pid, heartbeat, progress(*Progress), usage, warnings([]string), vertical, has_audio, asr_provider, hook_voice(bool)`
  - `type job.Job struct { Dir string; M Manifest }` (private mutex)
  - `job.Create(workDir, id string, opts Options, now time.Time) (*Job, error)`: creates the dir and writes the manifest with status `queued` and all stages `pending`.
  - `job.Open(workDir, id string) (*Job, error)`: returns `bad_input` ("job not found") when missing. It tolerates manifests that lack the new fields (e.g. demo-job).
  - `(*Job).Update(fn func(*Manifest)) error`: holds the mutex and writes atomically (`manifest.json.tmp` then rename).
  - `(*Job).Path(rel string) string`
  - `job.List(workDir string) ([]Manifest, error)`: folders sorted by name; skips folders with neither `manifest.json` nor `metadata.json`.
  - `job.IsStale(m Manifest, now time.Time) bool`
  - `job.ReapIfStale(j *Job, now time.Time) (bool, error)`: marks the job `failed`, sets `error` to `worker died (pid N, last heartbeat T)`, and flips any `running` stage to `failed`.
  - `(*Job).StartHeartbeat(ctx context.Context, interval time.Duration)`: sets `pid` and `heartbeat` immediately, then refreshes on each tick.
  - `job.AcquireSlot(workDir, jobID string, now time.Time) error`
  - `job.ReleaseSlot(workDir, jobID string)`

- [ ] **Step 1: Write failing tests**

```go
func TestCreateOpenRoundTrip(t *testing.T)     // Create → Open → M.Status=="queued", all 6 stages "pending", Options preserved
func TestOpenDemoJobManifest(t *testing.T)     // copy testdata/demo-job → Open ok, Status "done", ClipCount 3
func TestUpdateIsAtomic(t *testing.T)          // after Update no "manifest.json.tmp" remains; file parses as JSON
func TestIsStale(t *testing.T)                 // running + heartbeat now-61s → true; now-30s → false; queued + created now-61s + empty heartbeat → true; queued now-10s → false; done → false
func TestReapIfStale(t *testing.T)             // stale running job with stages.asr "running" → status "failed", stages.asr "failed", error has prefix "worker died (pid "
func TestAcquireSlotConcurrent(t *testing.T)   // 10 goroutines, 10 different queued jobs, AcquireSlot at once → exactly 1 nil; others *apperr.Error Code Busy with JobID of the winner
func TestAcquireSlotSelfAndStale(t *testing.T) // holder re-acquires its own slot → nil; holder job "done" → another job acquires; holder stale → reaped then acquired
```

- [ ] **Step 2: Run `go test ./internal/job/`.** Expected: FAIL.
- [ ] **Step 3: Implement.** The slot is the file `<workDir>/.active`, created with `os.O_CREATE|os.O_EXCL` and containing the job id. If the file exists: when it holds our own id, return nil. When the holder's manifest is missing or the holder is not `queued`/`running`, or `ReapIfStale` reaps it, delete the file and retry once. Otherwise return `Busy` with `JobID` set to the holder. Staleness thresholds are 60 s for both cases, per spec §6.3.
- [ ] **Step 4: Run `go test -race ./internal/job/`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: job workspace, atomic manifest, single active slot, stale reaping`.

---

### Task 5: Provider HTTP plumbing and ASR providers (Fish, Groq, Fake)

**Files:**
- Create: `internal/httpx/httpx.go`, `internal/httpx/multipart.go`, `internal/asr/asr.go`, `internal/asr/fish.go`, `internal/asr/groq.go`, `internal/asr/fake.go`
- Test: `internal/httpx/httpx_test.go`, `internal/asr/providers_test.go`

**Interfaces:**
- Consumes: `apperr`, `transcript` types, `timecode.Round2`.
- Produces:
  - `var httpx.Backoff = time.Second` (tests set 1 ms)
  - `httpx.NewClient() *http.Client` (10 min timeout)
  - `httpx.Do(ctx context.Context, c *http.Client, provider string, build func() (*http.Request, error)) ([]byte, error)`: returns the body on 2xx, read through `io.LimitReader` with a 64 MiB cap. Retries per the Global Constraints, and the final failure is `apperr.HTTP(...)`. Network errors and timeouts become `Provider` with `Retryable: true`.
  - `type httpx.Field struct { Name, Value string }`
  - `httpx.StreamMultipart(fields []Field, fileField, fileName, fileType, path string) (io.ReadCloser, string)`: uses an `io.Pipe` and a goroutine with `multipart.Writer`, copying the file with `io.Copy`. Returns the content type.
  - `type asr.Result struct { Words []transcript.Word; Segments []transcript.Sentence; Turns []transcript.SpeakerTurn; Language string; AudioSeconds float64; Raw []byte \`json:"-"\` }` (JSON `words,segments,turns,language,audio_seconds`)
  - `type asr.Provider interface { Name() string; MaxChunkSeconds() float64; Transcribe(ctx context.Context, audioPath, lang string) (Result, error) }`
  - `type asr.Fish struct { APIKey, Model, BaseURL string; HTTP *http.Client }`: `MaxChunkSeconds()` is 3300.
  - `type asr.Groq struct { APIKey, BaseURL string; HTTP *http.Client }`: `MaxChunkSeconds()` is 1200.
  - `type asr.Fake struct{}`: `MaxChunkSeconds()` is 1e9. `Transcribe` ignores the audio and returns `Segments` built exactly like `clipper.py:326-361`. Copy the 16 sentences verbatim, and round word times with `timecode.Round2`.

- [ ] **Step 1: Write failing tests** (all against `httptest.Server`)

```go
func TestDoRetriesThenSucceeds(t *testing.T)   // server: 429, 503, 200 → body returned, 3 requests, build called 3×
func TestDoNoRetryOn401(t *testing.T)          // 401 → 1 request, *apperr.Error Code Provider HTTPStatus 401 !Retryable
func TestDoExhausted(t *testing.T)             // always 500 → 4 requests, Retryable true
func TestStreamMultipartFieldsAndFile(t *testing.T) // server parses form: fields and file bytes equal the temp file contents (1 MiB random)
func TestFishRequestShape(t *testing.T)        // POST /v1/asr; header "model"=="transcribe-1-pro"; Authorization "Bearer k"; form ignore_timestamps=="false", tag_audio_events=="false", language=="id"; file field "audio"
func TestFishParsesWordsAndTurns(t *testing.T) // response {"text":"<|speaker:0|>Hi there.","duration":2.5,"segments":[{"text":"<|speaker:0|>Hi","start":0.1,"end":0.4},{"text":" there.","start":0.5,"end":0.9}],"speaker_turns":[{"speaker":"speaker:0","text":"Hi there.","start":0,"end":1}],"language":"en"} → Words ["Hi","there."], Turns len 1, AudioSeconds 2.5, Language "en"
func TestFishInvalidJSON(t *testing.T)         // 200 "not json" → Provider error with "Fish ASR returned invalid JSON"
func TestGroqRequestShape(t *testing.T)        // POST /openai/v1/audio/transcriptions; fields model=whisper-large-v3-turbo, response_format=verbose_json, two timestamp_granularities[] (word, segment); file field "file"
func TestGroqTopLevelWords(t *testing.T)       // {"segments":[{"start":0,"end":2,"text":" Hello world."}],"words":[{"word":"Hello","start":0,"end":0.8},{"word":"world","start":0.9,"end":1.6}],"duration":2} → Words len 2, Segments len 1
func TestFakeMatchesPythonGolden(t *testing.T) // transcript.Build(nil, Fake.Segments, nil) deep-equals internal/transcript/testdata/fake_transcript.json
```

- [ ] **Step 2: Run `go test ./internal/httpx/ ./internal/asr/`.** Expected: FAIL.
- [ ] **Step 3: Implement.** Fish strips `<\|[^|]*\|>` from word text, trims it, and drops empty words. Groq reads top-level `words`, falling back to per-segment `words`; this fixes the Python bug where real Groq captions came out empty. Groq `AudioSeconds` comes from `duration`. Set the `Raw` response bytes. The upload content type is `audio/ogg`.
- [ ] **Step 4: Run `go test ./internal/httpx/ ./internal/asr/`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: retrying provider HTTP, streaming multipart, Fish/Groq/fake ASR`.

---

### Task 6: ASR chunking for long audio

**Files:**
- Create: `internal/asr/chunk.go`
- Test: `internal/asr/chunk_test.go`

**Interfaces:**
- Consumes: `asr.Provider` and `asr.Result` (Task 5).
- Produces:
  - `type asr.Splitter func(ctx context.Context, src, dst string, start, dur float64) error` (`media.Runner.CutAudio` in Task 9 satisfies it)
  - `asr.MergeChunks(parts []Result, offsets []float64) Result`
  - `asr.TranscribeChunked(ctx context.Context, p Provider, audioPath string, durationS float64, lang, jobDir string, split Splitter) (Result, error)`: writes `asr_chunks/chunk_NN.ogg` (only when chunking) and `asr_raw/chunk_NN.json` for every call, including a single call.

- [ ] **Step 1: Write failing tests**

```go
func TestMergeChunksOffsetsAndDedupe(t *testing.T) // chunk0 words at 10, 1199, 1201(overlap) ; chunk1 (offset 1200) words at 0.5(→1200.5), 2 → merged starts [10,1199,1200.5,1202]; 1201 from chunk0 dropped
func TestMergeChunksSegmentsAndTurns(t *testing.T) // same boundary rule applied to Segments (and their Words shifted) and Turns
func TestTranscribeChunkedSingleCall(t *testing.T) // stub provider MaxChunkSeconds 1200, duration 600 → 1 Transcribe on audioPath, splitter never called, asr_raw/chunk_00.json exists
func TestTranscribeChunkedSplits(t *testing.T)     // duration 2500, max 1200 → splitter calls (0,1203),(1200,1203),(2400,100); 3 Transcribe calls; AudioSeconds summed
func TestTranscribeChunkedNoWordsIsNoSpeech(t *testing.T) // provider returns empty Result → *apperr.Error Code NoSpeech
```

- [ ] **Step 2: Run `go test ./internal/asr/ -run Chunk`.** Expected: FAIL.
- [ ] **Step 3: Implement.** Chunk length `L = p.MaxChunkSeconds()`. Chunk `i` covers `start = i*L` and `dur = min(L+3, durationS - i*L)`. When merging, keep items whose shifted start falls in `[offset_i, offset_{i+1})`, with no upper bound for the last chunk. Return `NoSpeech` when the merged result has no words and no segment text.
- [ ] **Step 4: Run `go test ./internal/asr/`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: ASR chunking with offset merge and overlap dedupe`.

---

### Task 7: Clip selection (DeepSeek), validation, fake clips

**Files:**
- Create: `internal/llm/types.go`, `internal/llm/deepseek.go`, `internal/llm/prompt.go`, `internal/llm/validate.go`, `internal/llm/fake.go`
- Test: `internal/llm/llm_test.go`

**Interfaces:**
- Consumes: `httpx.Do`, `apperr`, `transcript.Sentence`, `timecode`.
- Produces:
  - `type llm.Stamp float64` with `UnmarshalJSON`: a JSON number means seconds; a string goes through `timecode.Parse`.
  - `type llm.Score int` with `UnmarshalJSON`: accepts a number (rounded) or a numeric string; anything else becomes 50.
  - `type llm.Tags []string` with `UnmarshalJSON`: accepts an array, or a string split on spaces and commas.
  - `type llm.RawClip struct { Start, End Stamp; Title, Hook, Caption string; Hashtags Tags; ViralityScore Score \`json:"virality_score"\`; Reason string }`
  - `type llm.Clip struct`, which is the `segments.json` element with JSON keys `id,start,end,start_s,end_s,duration,duration_s,title,hook,caption,hashtags,virality_score,score,reason` (`start`/`end` are `Clock` strings).
  - `type llm.SelectOptions struct { TargetLen, MaxClips int; Lang string }`
  - `type llm.Usage struct { InputTokens, OutputTokens int }`
  - `type llm.DeepSeek struct { APIKey, Model, BaseURL string; HTTP *http.Client }`
  - `(llm.DeepSeek).Select(ctx context.Context, s []transcript.Sentence, o SelectOptions) ([]RawClip, Usage, error)`
  - `llm.BuildPrompt(s []transcript.Sentence, o SelectOptions) (system, user string)`
  - `llm.Validate(raw []RawClip, s []transcript.Sentence, durationS float64, maxClips int) []Clip`
  - `llm.FakeClips() []Clip`: verbatim from `clipper.py:450-499`.

- [ ] **Step 1: Write failing tests**

```go
func TestRawClipFlexibleJSON(t *testing.T)   // {"start":85.5,"end":"01:30","virality_score":"77","hashtags":"#a #b"} → Start 85.5, End 90, Score 77, Hashtags ["#a","#b"]
func TestBuildPrompt(t *testing.T)           // system starts with the clipper.py:523-529 text; contains "Target clip length about 45s", "json", the example object; Lang "" → "the same language as the transcript"; user lines "[00:00:04.500] (S1) Rule number one..." (speaker tag only when set)
func TestDeepSeekRequestShape(t *testing.T)  // POST /chat/completions body: model "deepseek-flash", response_format.type "json_object", thinking.type "disabled", temperature 0.3, max_tokens 4000
func TestDeepSeekBlankContentRetries(t *testing.T) // content "   " twice then valid → success after 3 calls; always blank → Provider error "DeepSeek returned no clips"
func TestValidateClampsAndSnaps(t *testing.T) // sentences [0-10],[10-20],[20-30],[30-40], duration 40: raw {9.6, 29.4} → snap 10..30, pad → start_s 9.8, end_s 30.2; raw {21, 500} → clamp end 40, snap 20..40, pad → 19.8..40 (pad capped at duration)
func TestValidateDropsAndDedupes(t *testing.T) // dur<15 dropped; dur>180 dropped; two clips overlapping 50% → only higher score kept; sorted by score desc; ids 1..n; maxClips respected; duration = RoundToEven(dur)
func TestFakeClips(t *testing.T)             // FakeClips() deep-equals ../captions/testdata/fake_clips.json (3 clips, durations 35/41/55, scores 88/72/45)
```

- [ ] **Step 2: Run `go test ./internal/llm/`.** Expected: FAIL.
- [ ] **Step 3: Implement.** Prompt additions get appended after the Python contract exactly as follows: ` Target clip length about {TargetLen}s. Write title, hook, caption and hashtags in {lang}. Return json only, like: {"clips":[{"start":"00:01:02.500","end":"00:01:47.000","title":"...","hook":"...","caption":"...","hashtags":["#tag"],"virality_score":87,"reason":"..."}]}`. In `Validate`, snap start to the sentence `Start` nearest by absolute difference and end to the nearest sentence `End`. Drop the clip if `end ≤ start` after snapping. Pad by 0.2 s within `[0,duration]`. Overlap is measured as the overlap length divided by the shorter clip's length, with a limit of 0.30. `Usage` comes from `usage.prompt_tokens` and `usage.completion_tokens`.
- [ ] **Step 4: Run `go test ./internal/llm/`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: DeepSeek clip selection with strict validation`.

---

### Task 8: Hook voice TTS (Fish)

**Files:**
- Create: `internal/tts/fish.go`
- Test: `internal/tts/fish_test.go`

**Interfaces:**
- Consumes: `httpx.Do`, `apperr`.
- Produces: `type tts.Fish struct { APIKey, Model, BaseURL, VoiceID string; HTTP *http.Client }` and `(tts.Fish).Synthesize(ctx context.Context, text, dst string) (int, error)`. The int is the number of UTF-8 bytes billed. `dst` is written to `dst+".tmp"` first, then renamed.

- [ ] **Step 1: Write failing tests**

```go
func TestFishTTSRequest(t *testing.T)  // POST /v1/tts, header model "s2.1-pro", JSON {"text":"Stop doing this","reference_id":"v1","format":"mp3","mp3_bitrate":128,"normalize":true}; chunked response body → dst bytes equal; returns 15
func TestFishTTSNoVoiceOmitsField(t *testing.T) // VoiceID "" → body has no "reference_id" key
func TestFishTTSError(t *testing.T)    // 402 → Provider error, Provider "fish", Hint mentions "FISH_VOICE_ID" when status is 400/404/422, "credit" when 402; no dst file left behind
```

- [ ] **Step 2: Run `go test ./internal/tts/`.** Expected: FAIL.
- [ ] **Step 3: Implement it.**
- [ ] **Step 4: Run `go test ./internal/tts/`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: Fish TTS client for hook voice-over`.

---

### Task 9: Bundled fonts and the ffmpeg/ffprobe/yt-dlp runner

**Files:**
- Create: `internal/fonts/fonts.go`, `internal/fonts/files/` (`LiberationSans-Regular.ttf`, `LiberationSans-Bold.ttf`, `LiberationMono-Regular.ttf`, `LiberationMono-Bold.ttf`, `Anton-Regular.ttf`, `LICENSE-Liberation.txt`, `OFL-Anton.txt`), `internal/media/runner.go`, `internal/media/render.go`, `internal/media/ytdlp.go`, `internal/testutil/ffmpeg.go`
- Test: `internal/fonts/fonts_test.go`, `internal/media/render_test.go`, `internal/media/runner_test.go`

**Interfaces:**
- Consumes: `apperr`.
- Produces:
  - `fonts.Extract(dir string) error`: writes the embedded files and skips files that already exist with the same size.
  - `type media.Runner struct { FFmpeg, FFprobe, YtDlp string; Threads int; Nice bool; Log io.Writer }`
  - `media.NewRunner(log io.Writer) Runner`: binaries come from PATH, `Threads: 2`, and `Nice` is true when `runtime.GOOS=="linux"` and `nice` is on PATH.
  - `type media.ProbeInfo struct { DurationS float64; Width, Height int; FPS float64; VideoCodec, AudioCodec string }`, plus `(ProbeInfo).Vertical() bool` (`w/h ≤ 0.6`) and `HasAudio() bool`.
  - `(Runner).Probe(ctx context.Context, path string) (ProbeInfo, error)`
  - `(Runner).ExtractAudio(ctx context.Context, src, dst string) error`: `-vn -ac 1 -ar 16000 -c:a libopus -b:a 32k`.
  - `(Runner).CutAudio(ctx context.Context, src, dst string, start, dur float64) error`: matches `asr.Splitter`.
  - `(Runner).Download(ctx context.Context, url, dst, cookies string) error`
  - `(Runner).SynthFakeSource(ctx context.Context, dst string, seconds int) error`: `clipper.py:277-286`.
  - `(Runner).SynthTone(ctx context.Context, dst string, seconds float64) error`: `sine=frequency=440` to mp3.
  - `type media.RenderParams struct { Source string; Start, End float64; ASSRel, FontsDirRel string; Vertical, HasAudio bool; HookAudio string; HookWindow float64; Out string; Dir string }`
  - `media.BuildRenderArgs(p RenderParams, threads int) []string`
  - `(Runner).Render(ctx context.Context, p RenderParams) error`: runs with `cmd.Dir = p.Dir`, writes `<Out without .mp4>.tmp.mp4`, then renames it to `Out`.
  - `(Runner).Poster(ctx context.Context, clip, dst string) error`
  - `testutil.RequireFFmpeg(t *testing.T)`: skips the test when ffmpeg is missing or under `-short`.
  - Every runner error is `apperr.Media` and includes the last 20 stderr lines in the message. A missing binary is `apperr.Config` naming the binary.

- [ ] **Step 1: Get the fonts.**
  1. Download `https://github.com/liberationfonts/liberation-fonts/releases/download/2.1.5/liberation-fonts-ttf-2.1.5.tar.gz` and `https://github.com/google/fonts/raw/main/ofl/anton/Anton-Regular.ttf` plus `.../ofl/anton/OFL.txt` into a fresh scratch dir.
  2. Extract only the 4 Liberation TTFs and the Liberation `LICENSE` file.
  3. Copy everything into `internal/fonts/files/`.
  4. Verify each `.ttf` begins with bytes `00 01 00 00`.
- [ ] **Step 2: Write failing tests**

```go
func TestExtractFonts(t *testing.T)        // Extract(tmp) twice → 7 files, second call writes nothing (mtime unchanged)
func TestBuildRenderArgsLandscapeNoHook(t *testing.T) // contains "-ss","812.3","-to","856.9" before "-i"; -vf == "crop='trunc(min(iw,ih*9/16)/2)*2':ih:'(iw-min(iw,ih*9/16))/2':0,scale=1080:1920,fps=30,ass=clips/01.ass:fontsdir=../.fonts"; "-threads","2"; "-preset","veryfast"; "-crf","21"; "-movflags","+faststart"; maps "0:v:0" and "0:a:0?"
func TestBuildRenderArgsVertical(t *testing.T) // -vf starts "scale=1080:1920:force_original_aspect_ratio=decrease,pad=1080:1920:(ow-iw)/2:(oh-ih)/2,fps=30,"
func TestBuildRenderArgsHookDucking(t *testing.T) // HookAudio set, HookWindow 3.4 → second -i is hook file; -filter_complex contains "volume='if(lt(t,3.25),0.2,if(lt(t,3.4),0.2+0.8*(t-3.25)/0.15,1))':eval=frame", "adelay=150:all=1", "amix=inputs=2:duration=first:dropout_transition=0:normalize=0"; maps "[v]" and "[a]"
func TestBuildRenderArgsHookNoSourceAudio(t *testing.T) // HasAudio false + hook → audio graph is only "[1:a]adelay=150:all=1,apad[a]" and "-shortest"
func TestRunnerProbeAndRender(t *testing.T) // RequireFFmpeg; SynthFakeSource 20s → Probe Width 1280 Height 720 DurationS≈20 AudioCodec "aac"; Render 2→8s with a trivial .ass + SynthTone hook → output Probe Width 1080 Height 1920 VideoCodec "h264" AudioCodec "aac" DurationS∈[5.9,6.1]; no *.tmp.mp4 left; Poster → 1080x1920 jpg
func TestDownloadBotCheckError(t *testing.T) // YtDlp = path to a tiny Go-built fake (testdata/fakeytdlp) printing "ERROR: Sign in to confirm you're not a bot" and exit 1 → Media error with Hint containing "--cookies"
```

- [ ] **Step 3: Run `go test ./internal/fonts/ ./internal/media/`.** Expected: FAIL.
- [ ] **Step 4: Implement.** Arg order: `[-ss S -to E] -i Source [-i Hook] (-vf VF | -filter_complex G) -map ... encode flags Out.tmp.mp4`. yt-dlp args: `--no-playlist -f "bv*[height<=1080][vcodec^=avc1]+ba[ext=m4a]/bv*[height<=1080]+ba/b[height<=1080]/b" --merge-output-format mp4 [--cookies F] -o dst url`. Nice wrapping prepends `nice -n 10` to the argv. Floats in args use `strconv.FormatFloat(v,'f',-1,64)`.
- [ ] **Step 5: Run `go test ./internal/fonts/ ./internal/media/`.** Expected: PASS (real ffmpeg on the dev box).
- [ ] **Step 6: Commit** `feat: bundled OFL fonts and ffmpeg/ffprobe/yt-dlp runner`.

---

### Task 10: Pipeline stages, dependencies, result report

**Files:**
- Create: `internal/pipeline/deps.go`, `internal/pipeline/run.go`, `internal/pipeline/ingest.go`, `internal/pipeline/asr.go`, `internal/pipeline/normalize.go`, `internal/pipeline/selectstage.go`, `internal/pipeline/render.go`, `internal/pipeline/package.go`, `internal/report/report.go`
- Test: `internal/pipeline/pipeline_test.go`, `internal/pipeline/e2e_test.go`, `internal/report/report_test.go`

**Interfaces:**
- Consumes: everything from Tasks 1–9.
- Produces:
  - `type pipeline.Selector interface { Select(ctx context.Context, s []transcript.Sentence, o llm.SelectOptions) ([]llm.RawClip, llm.Usage, error) }`
  - `type pipeline.Synth interface { Synthesize(ctx context.Context, text, dst string) (int, error) }`
  - `type pipeline.Deps struct { Media media.Runner; ASR asr.Provider; LLM Selector; TTS Synth; HookVoice bool; Templates []captions.Template; Log io.Writer; Now func() time.Time }`
  - `pipeline.NewDeps(cfg config.Config, opts job.Options, log io.Writer) (Deps, []string, error)`: returns warnings. Key checks:
    - `asr=fish` needs `FISH_API_KEY`; `asr=groq` needs `GROQ_API_KEY`; real select needs `DEEPSEEK_API_KEY`. A missing key is a `Config` error naming the key.
    - Fake mode needs no keys. It uses `asr.Fake`, and its `TTS` is a tone synth built on `Runner.SynthTone` (2.0 s).
    - Real `tts.Fish.VoiceID` is `opts.VoiceID`, falling back to `cfg.FishVoiceID`. Models come from `cfg.FishASRModel`, `cfg.FishTTSModel` and `cfg.DeepSeekModel`.
  - `pipeline.ResolveHookVoice(opts job.Options, cfg config.Config) (bool, string, error)`:
    - `off` → false.
    - `on` → true. Real mode without `FISH_API_KEY` is a `Config` error.
    - `auto` → fake: true. Real: true when `FISH_API_KEY` is set, otherwise false with the warning `hook voice off: FISH_API_KEY not set`.
  - `pipeline.Run(ctx context.Context, j *job.Job, d Deps, fromStage string) error`: sets `status` to running then done/failed, and sets `error` plus `error_info` (with `Stage`) on failure. Prints `--> Stage: <s>` and `skip <s> (already done)` to `d.Log`.
  - `type report.Result struct`: the spec §6.2 result JSON. Built by `report.Build(j *job.Job) (Result, error)`, which reads the manifest and `metadata.json` and resolves absolute `file`/`srt`/`poster` paths.
  - `report.Error(jobID string, err error) map[string]any` → `{"ok":false,"job_id":...,"error":<apperr.Error>}`

- [ ] **Step 1: Write failing unit tests** (stub `Selector`/`Synth`/`asr.Provider`; real ffmpeg only where noted)

```go
func TestResolveHookVoice(t *testing.T)            // table over off/on/auto × fake/real × key set/unset, incl. the warning text and Config error
func TestNewDepsMissingKeys(t *testing.T)          // asr fish w/o FISH_API_KEY → Config error message contains "FISH_API_KEY"; real select w/o DEEPSEEK_API_KEY → contains "DEEPSEEK_API_KEY"
func TestASRStageNoAudioIsNoSpeech(t *testing.T)   // manifest has_audio=false → asr stage returns NoSpeech; stub provider call count 0
func TestIngestLocalFileNoCopy(t *testing.T)       // RequireFFmpeg; SynthFakeSource 10s outside the job dir → ingest: no source.mp4 in job dir, source_path absolute, duration_s≈10, has_audio true, audio.ogg exists
func TestSelectStageWritesValidatedSegments(t *testing.T) // stub returns 2 raw clips (one invalid 5s) → segments.json has 1 clip; usage tokens recorded in manifest
func TestRenderReusesCachedHookVoice(t *testing.T) // RequireFFmpeg; pre-create clips/01_hook.mp3 via SynthTone → render stage; stub Synth call count 0
func TestRunSkipsDoneStagesAndFromStage(t *testing.T) // stages all "done" → 6 "skip" lines, no stage funcs run; fromStage "render" → render+package rerun only
func TestRunRecordsFailure(t *testing.T)           // stub ASR returns apperr.HTTP("fish",401,..) → manifest status failed, stages.asr failed, error contains "fish HTTP 401", error_info.stage=="asr", later stages pending
func TestReportBuild(t *testing.T)                 // from a packaged fixture → Result.OK true, clip File absolute and ends "clips/01_<slug>.mp4", Usage copied, Warnings copied
```

- [ ] **Step 2: Write failing fake end-to-end test** `TestFakePipelineE2E` (calls `RequireFFmpeg`; work dir is `t.TempDir()`):
  1. `job.Create(...,"demo2", Options{Fake:true, Template:"karaoke-classic", HookVoice:"auto", TargetLen:45, MaxClips:10})`, then `Run` → nil.
  2. Assert these files exist: `source.mp4`, `audio.ogg`, `asr.json`, `transcript.json`, `segments.json`, `metadata.json`, plus `clips/` with 3× `NN_slug.mp4`, 3× `NN.srt`, 3× `NN_poster.jpg`, 3× `NN.ass` and 3× `NN_hook.mp3`.
  3. All 6 manifest stages are `done`.
  4. ffprobe every mp4: 1080×1920, h264/aac, duration within [20,59] (35/41/55 ±0.2). Every poster is 1080×1920.
  5. In every `.ass` Default cue (tags stripped), there is no `. `, `? ` or `! `.
  6. `metadata.json` clips carry the keys `id,start,end,duration,duration_s,virality_score,score,caption_template,title,hook,caption,hashtags,filename,srt,hook_voice,poster`, with `srt == "/api/jobs/demo2/srt/<id>"`.
  7. Re-`Run` the same job: the log contains `skip` exactly 6 times.
  8. Fresh job `demo2b` with `Template:"bold-pop"`: its `01.ass` Style Default line differs from demo2's.
- [ ] **Step 3: Run `go test ./internal/pipeline/ ./internal/report/`.** Expected: FAIL.
- [ ] **Step 4: Implement the stages per spec §6.4.**
  - **Ingest:** for a URL, `Download` to `source.mp4`. For a local file, resolve to an absolute path, return `BadInput` if it's missing, and store it in `source_path`. For fake, `SynthFakeSource(150)`. Then `Probe` and record `duration_s`, `vertical`, `has_audio`. Run `ExtractAudio` only when the source has audio.
  - **ASR:** `TranscribeChunked`, then write `asr.json`, set `usage.asr_audio_s`, and set `asr_provider`.
  - **Normalize:** `transcript.Build`, then `AssignSpeakers`, then write `transcript.json`.
  - **Select:** fake uses `FakeClips()`; real uses `Select` then `Validate`. Return `Provider` "no usable clips" when the result is empty. Write `segments.json`.
  - **Render:** per clip, in order:
    1. Hook voice, when enabled and the hook is non-empty. Use the cached file if it exists and is non-empty. Otherwise call `Synthesize`, adding the bytes to `usage.tts_bytes` (real mode only).
    2. Set `W = max(3.0, probe(hook).DurationS + 0.4)`, or 3.0 when there is no voice.
    3. Write `clips/NN.ass` with `FontMap: captions.MapFont`.
    4. `fonts.Extract(<workDir>/.fonts)`, then `Render` with `ASSRel` `clips/NN.ass` and `FontsDirRel` `../.fonts`.
    5. Render the poster and write the SRT.
    6. Update `progress`.
  - **Package:** write `metadata.json` (port of `clipper.py:797-837`, plus `hook_voice` and `poster`), then set `clip_count`.
  - **Template:** read from `d.Templates` via `captions.Find`.
- [ ] **Step 5: Run `go test ./internal/pipeline/ ./internal/report/ -v -run .`.** Expected: PASS. Record the e2e wall time in the commit message body.
- [ ] **Step 6: Commit** `feat: resumable six-stage pipeline with hook voice-over and result report`.

---

### Task 11: CLI commands and detached worker

**Files:**
- Create: `internal/cli/cli.go`, `internal/cli/args.go`, `internal/cli/commands.go`, `internal/worker/spawn.go`, `internal/worker/spawn_unix.go` (`//go:build !windows`), `internal/worker/spawn_windows.go`
- Modify: `cmd/new-clipper/main.go` (becomes `os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))`)
- Test: `internal/cli/cli_test.go`

**Interfaces:**
- Consumes: `pipeline`, `report`, `job`, `config`, `captions`, `web.TemplatesJSON`, `apperr`.
- Produces:
  - `cli.Main(args []string, stdout, stderr io.Writer) int`
  - `cli.ParseInterspersed(fs *flag.FlagSet, args []string) ([]string, error)`: lets flags appear after positional arguments.
  - `var cli.Spawn = worker.Spawn` (tests replace it)
  - `worker.Spawn(exe, workDir, jobID string) (int, error)`: starts `exe resume <jobID> --work-dir <workDir>` with stdout/stderr redirected to `<job>/run.log`. Uses `Setsid` on unix and `DETACHED_PROCESS|CREATE_NEW_PROCESS_GROUP` on Windows, then calls `Process.Release`.
  - Commands and flags exactly as spec §6.2.
  - `main` loads `.env` from the cwd and then from the binary's directory before `config.FromEnv()`.

- [ ] **Step 1: Write failing tests** (each calls `Main` with buffers and asserts that stdout is exactly one JSON object)

```go
func TestParseInterspersed(t *testing.T)       // ["https://x","--lang","id","--max-clips","5"] → pos ["https://x"], lang "id", max 5
func TestRunFakeJSONAndExit(t *testing.T)      // RequireFFmpeg; Main(["run","--fake","demo3","--work-dir",tmp]) → 0; JSON ok true, status "done", len(clips)==3, clips[0].file absolute & exists; stderr contains "--> Stage: ingest"
func TestRunMissingFileIsBadInput(t *testing.T) // Main(["run","nope.mp4","--work-dir",tmp]) → 2; error.code "bad_input"; no job dir created
func TestRunMissingKeyIsConfig(t *testing.T)   // existing file, FISH_API_KEY unset → 3; error.message contains "FISH_API_KEY"
func TestBusy(t *testing.T)                    // AcquireSlot for running job "a" with fresh heartbeat → Main(["start",file]) → 6, error.code "busy", job_id "a"
func TestStartSpawnsWorker(t *testing.T)       // Spawn stubbed → 0; JSON {ok:true,status:"queued",job_id,work_dir,log}; stub received that job id; slot held by it
func TestWaitTimeoutStillRunning(t *testing.T) // running job, fresh heartbeat, --timeout 1s → 7, error.code "still_running"
func TestWaitFailedJob(t *testing.T)           // failed manifest with error_info provider 401 → exit 4, ok false
func TestStatusReapsStale(t *testing.T)        // stale running job → status JSON status "failed", error starts "worker died"
func TestCleanKeepsUserFile(t *testing.T)      // done job with source_path outside job dir + audio.ogg → clean removes audio.ogg, user file still exists; URL job's source.mp4 removed; JSON lists freed_bytes
func TestTemplatesAndVersion(t *testing.T)     // templates → 8 entries {id,name,effect}; version → {"ok":true,"version":"dev"}
func TestList(t *testing.T)                    // two job dirs → {"ok":true,"jobs":[{job_id,status,source,created,clip_count}×2]} sorted by job_id
func TestResumeReplaysOptions(t *testing.T)    // RequireFFmpeg; fake job created with Template "bold-pop", render stage reset → resume → 01.ass has bold-pop style (Python bug: resume forced fake defaults)
```

- [ ] **Step 2: Run `go test ./internal/cli/`.** Expected: FAIL.
- [ ] **Step 3: Implement.**
  - `run`: pre-validates a local input's existence (`BadInput`, before any job dir exists), builds `NewDeps`, then `AcquireSlot`, `Create` (or `Open` when `--job-id` exists, with warning `job exists: resuming with stored options`), `StartHeartbeat` and `pipeline.Run`. It always calls `ReleaseSlot` and prints `report.Build` or `report.Error`.
  - `start`: does the same up to `Create`, then calls `Spawn` and returns.
  - `resume`: opens the job, rebuilds `Deps` from the stored options, and runs.
  - `wait`: polls every 2 s, calling `ReapIfStale` on each poll.
  - Fake mode uses the positional argument as the job id, as in Python.
  - The exit code comes from `apperr.ExitCode`. For `wait` and `status` on a failed job, it is the exit code of `error_info`.
- [ ] **Step 4: Run `go test ./internal/cli/`, then `go build ./cmd/new-clipper && ./new-clipper.exe run --fake smoke --work-dir .tmp/w`.** Expected: PASS, and the binary prints the result JSON.
- [ ] **Step 5: Commit** `feat: agent-first CLI with background start/wait/status`.

---

### Task 12: Web server (`serve`) compatible with the existing UI

**Files:**
- Create: `internal/server/server.go`, `internal/server/api.go`, `internal/server/files.go`, `work/demo-job/` (copied from `../ai-clipper/work/demo-job/`), `scripts/ui-checks/check-overflow.js`, `scripts/ui-checks/check-captions.js`, `scripts/ui-checks/check-wiring.js` (copied unchanged)
- Modify: `internal/cli/commands.go` (adds `serve [--addr]`)
- Test: `internal/server/server_test.go`

**Interfaces:**
- Consumes: `job`, `captions.BuildSRT`, `transcript`, `web.Static`, `web.TemplatesJSON`, `worker.Spawn`, `naming.JobID`.
- Produces: `server.New(workDir string, spawn func(workDir, jobID string) (int, error), now func() time.Time) http.Handler`. Routes and response shapes are a port of `server.py` (`do_GET`, `do_POST`): indent-2 JSON, `Access-Control-Allow-Origin: *`, `error: null` when there is no error, and the same defaulting for `created`, `stages`, `duration`, `score` and `caption_template`.

- [ ] **Step 1: Write failing tests** (`httptest.NewServer(server.New(tmpWorkWithDemoJob, stubSpawn, fixedNow))`)

```go
func TestVerifyPyParity(t *testing.T) // the 8 verify.py criteria: GET / 200 & body has "AI Clipper","Start clipping","Virality"; /api/jobs has "demo-job"; /api/jobs/demo-job clips 3, scores [88,72,45], durations [41,75,12]; /api/jobs/demo-job/srt/1 prefix "1\n00:00:00"; /job.html?id=demo-job has "The 3 rules of great data pipelines","Download MP4","Copy caption"; both JSON bodies strict-parse
func TestCaptionTemplatesEndpoint(t *testing.T) // GET /api/caption-templates → 8 items, body bytes == web.TemplatesJSON
func TestPostJobs(t *testing.T)       // {"url_or_path":"fake:mytest","mode":"fake"} → 201 {"job_id":"fake-mytest-20261122-101500","mode":"fake","status":"queued"}; stub spawn called; manifest options.fake true
func TestPostJobsValidation(t *testing.T) // empty → 400 {"error":"url_or_path is required"}; "a\nb" → 400 {"error":"invalid characters in url_or_path"}; bad JSON → 400
func TestPostJobsBusy(t *testing.T)   // slot held by running job "x" → 409 {"error":"a job is already running","job_id":"x"}
func TestPostJobsInjectionInert(t *testing.T) // "x; echo pwned > pwned.txt" mode real → 201, spawn receives that job; the option Input string is stored verbatim (never passed through a shell)
func TestUnknownJob404(t *testing.T)  // /api/jobs/nope → 404 {"error":"not found"}
func TestWorkFilesRangeAndTraversal(t *testing.T) // GET /work/demo-job/manifest.json with Range bytes=0-9 → 206, 10 bytes; /work/../go.mod and /work/demo-job/..%2f..%2fgo.mod → 404
func TestDefaultAddr(t *testing.T)    // cli serve flag default "127.0.0.1:8765"; PORT=9000 → "127.0.0.1:9000"
```

- [ ] **Step 2: Run `go test ./internal/server/`.** Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Serve `/work/...` through `os.OpenRoot(workDir)` with `http.ServeContent`.
  - Serve static files from `web.Static`, using the content types from `server.py:344-357`.
  - `POST /api/jobs` turns the body into `job.Options` (with `mode=="fake"` → `Fake:true`, Input = job id as in Python), then calls `AcquireSlot`, `Create` and `spawn`.
  - `GET /api/jobs/<id>` calls `ReapIfStale` before responding.
- [ ] **Step 4: Run `go test ./internal/server/`.** Expected: PASS.
- [ ] **Step 5: Live compatibility check.**
  1. `go build -o .tmp/nc.exe ./cmd/new-clipper` and start `.tmp/nc.exe serve` in the background (bounded).
  2. Run `python ../ai-clipper/verify.py` (it uses the already-running server on 8765). Expected: `ALL 8 ACCEPTANCE CRITERIA PASSED!`.
  3. Then run `node scripts/ui-checks/check-overflow.js`, `node scripts/ui-checks/check-captions.js` and `node scripts/ui-checks/check-wiring.js` from the repo root. Expected: each exits 0.
  4. Kill the server. Paste the key output lines into the commit body. If Chrome is unavailable, record `NOT RUN: <reason>`.
- [ ] **Step 6: Commit** `feat: serve the unchanged web UI and API from the Go binary`.

---

### Task 13: `doctor`, build scripts, VM setup, VM-sized run

**Files:**
- Create: `internal/cli/doctor.go`, `scripts/build.sh`, `scripts/build.ps1`, `scripts/setup-vm.sh`
- Test: `internal/cli/doctor_test.go`

**Interfaces:**
- Consumes: `media.NewRunner`, `config`.
- Produces: `new-clipper doctor [--offline]` → `{"ok":bool,"checks":[{"name","ok","required","detail"}]}`.
  - Required checks: `ffmpeg`, `ffprobe`, `libass` (` ass ` in `ffmpeg -filters`), `libx264` and `libopus` (`ffmpeg -encoders`).
  - Optional checks: `yt-dlp`, and one key presence check per provider (reporting `set`/`missing`, never the value).
  - Network checks (skipped with `--offline`): HTTPS GET to `api.fish.audio`, `api.groq.com` and `api.deepseek.com` with a 5 s timeout, where any HTTP status counts as reachable.
  - Exits 3 when a required check fails.

- [ ] **Step 1: Write failing tests**

```go
func TestDoctorOffline(t *testing.T)       // RequireFFmpeg; ["doctor","--offline"] → 0, checks include ffmpeg/ffprobe/libass/libx264/libopus all ok
func TestDoctorMissingFFmpeg(t *testing.T) // PATH="" → 3, check "ffmpeg" ok false required true
func TestDoctorNeverPrintsKeys(t *testing.T) // FISH_API_KEY="secret-123" → stdout lacks "secret-123", has "set"
```

- [ ] **Step 2: Run `go test ./internal/cli/ -run Doctor`.** Expected: FAIL.
- [ ] **Step 3: Implement `doctor` and the scripts.**
  - `build.sh`/`build.ps1`: `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.Version=$(git describe --always --dirty)" -o dist/new-clipper-linux-amd64 ./cmd/new-clipper`, plus a native build.
  - `setup-vm.sh` (bash, `set -euo pipefail`):
    1. If `sudo -n true` works, run `sudo apt-get update && sudo apt-get install -y ffmpeg`. Otherwise download a static ffmpeg build (`https://johnvansickle.com/ffmpeg/releases/ffmpeg-release-amd64-static.tar.xz`) into `~/.local/bin`.
    2. Install yt-dlp from `https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux` to `~/.local/bin/yt-dlp` with `chmod +x`.
    3. Print the PATH hint, then run `new-clipper doctor --offline` if the binary is on PATH.
- [ ] **Step 4: Run `go test ./internal/cli/`, then `bash scripts/build.sh`.** Expected: PASS, and `dist/new-clipper-linux-amd64` exists.
- [ ] **Step 5: VM-sized run.** With Docker Desktop running:

```bash
docker run --rm --cpus 2 --memory 8g -v "$PWD:/src" ubuntu:24.04 bash -c \
 "apt-get update -qq && apt-get install -y -qq sudo time curl xz-utils ca-certificates >/dev/null && bash /src/scripts/setup-vm.sh && \
  /src/dist/new-clipper-linux-amd64 doctor --offline && \
  /usr/bin/time -v /src/dist/new-clipper-linux-amd64 run --fake vmtest --work-dir /tmp/w > /tmp/out.json && \
  cat /tmp/out.json | head -c 400 && ffmpeg -loglevel error -ss 5 -i /tmp/w/vmtest/clips/01_*.mp4 -frames:v 1 /src/.tmp/vm-frame.png"
```

  Expected:
  - `doctor` exits 0 and the run exits 0.
  - `Maximum resident set size` < 1,500,000 kB. Record it and the `Elapsed (wall clock)` value.
  - Open `.tmp/vm-frame.png` and confirm the captions render in a real font (not boxes).
  
  Then repeat the frame check with `--template hype-emoji` for the 🔥 prefix. If the emoji renders as a box, set the emoji prefix to off in `BuildASS` when `FontMap != nil`, adjust the test, and note the change. If Docker is unavailable, record `NOT RUN: <reason>`.
- [ ] **Step 6: Commit** `feat: doctor, cross-compile and VM setup scripts` with the measured RSS and wall time in the body.

---

### Task 14: Agent skill, docs, real smoke test, push

**Files:**
- Create: `SKILL.md`, `README.md`, `.env.example`, `scripts/dev/real-smoke.sh`

**Interfaces:**
- Consumes: the finished CLI.

- [ ] **Step 1: Write `SKILL.md`** following spec §6.10.
  - Frontmatter: `name: new-clipper` and `description: Turn a long video (YouTube URL or file) into 9:16 shorts with captions and a voiced hook. Use when asked to clip, cut or make shorts/reels/TikToks from a video.`
  - Sections: Prerequisites (`doctor`), Quick run (`run` for videos up to ~5 min), Long videos (`start` → `wait --timeout 300` loop until exit ≠ 7), Reading the result, Exit codes and what to do (the exact table from Global Constraints with actions), YouTube blocked (`--cookies` or local file), Provider down (`--asr groq`), Cost, Disk (`clean --done`), Testing without keys (`--fake`).
  - Every command shown in it must run as written against the built binary.
- [ ] **Step 2: Write `README.md`** (what it is, install via `setup-vm.sh` and the binary, `.env`, commands, web UI via `ssh -L 8765:127.0.0.1:8765`, cost table from spec §9, dev: `go test ./...`). Write `.env.example` with every env name from the Global Constraints and placeholder values.
- [ ] **Step 3: Verify the docs.** Run every command in `SKILL.md`'s Quick run and Testing-without-keys sections against `.tmp/nc.exe` with `--fake`. Expected: exit 0 with the result JSON.
- [ ] **Step 4: Real smoke test (only if keys exist).** `scripts/dev/real-smoke.sh`:
  1. When `FISH_API_KEY` and `DEEPSEEK_API_KEY` are set, generate ~60 s of speech with Fish TTS from a fixed Indonesian/English paragraph.
  2. Mux it with `testsrc2` into `.tmp/speech.mp4`.
  3. Run `new-clipper run .tmp/speech.mp4 --asr fish --max-clips 2`, and with `GROQ_API_KEY` also `--asr groq`.
  4. Expected: exit 0, ≥ 1 clip, a karaoke `.ass` with real words, `NN_hook.mp3` present, and `usage` populated.
  
  Without keys, report `NOT RUN (no API keys)`. Never fabricate output.
- [ ] **Step 5: Run the full check: `go vet ./... && go test ./... && bash scripts/build.sh`.** Expected: all PASS.
- [ ] **Step 6: Commit** `docs: agent SKILL.md, README, env example, smoke script`, then `git push` (the repo-local credential helper pushes as `ayarzuki`).
