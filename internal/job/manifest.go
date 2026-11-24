// Package job owns a job's workspace: the manifest (status, stages, options),
// atomic persistence, stale-worker detection and the single active slot.
package job

import (
	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/media"
)

var Stages = []string{"ingest", "asr", "normalize", "select", "render", "package"}

type Options struct {
	Input     string `json:"input"`
	Fake      bool   `json:"fake"`
	ASR       string `json:"asr"`
	Lang      string `json:"lang"`
	Template  string `json:"template"`
	TargetLen int    `json:"target_len"`
	MaxClips  int    `json:"max_clips"`
	HookVoice string `json:"hook_voice"`
	VoiceID   string `json:"voice_id"`
	Cookies   string `json:"cookies"`
	// Layout is auto, split (gameplay top, facecam bottom) or center.
	Layout  string `json:"layout,omitempty"`
	Facecam string `json:"facecam,omitempty"`
	// Captions is auto, streamer (drop game and video voices) or all.
	Captions string `json:"captions,omitempty"`
}

type Progress struct {
	Stage string `json:"stage"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

type Usage struct {
	ASRAudioS       float64 `json:"asr_audio_s"`
	LLMInputTokens  int     `json:"llm_input_tokens"`
	LLMOutputTokens int     `json:"llm_output_tokens"`
	TTSBytes        int     `json:"tts_bytes"`
}

// Manifest keeps every key ai-clipper's UI reads; the rest is additive.
type Manifest struct {
	JobID       string            `json:"job_id"`
	Source      string            `json:"source"`
	SourcePath  string            `json:"source_path,omitempty"`
	Status      string            `json:"status"`
	ClipCount   int               `json:"clip_count"`
	Created     string            `json:"created"`
	TargetLenS  int               `json:"target_len_s"`
	DurationS   float64           `json:"duration_s"`
	Stages      map[string]string `json:"stages"`
	Error       string            `json:"error,omitempty"`
	ErrorInfo   *apperr.Error     `json:"error_info,omitempty"`
	Options     Options           `json:"options"`
	PID         int               `json:"pid,omitempty"`
	ReapedPID   int               `json:"reaped_pid,omitempty"`
	Heartbeat   string            `json:"heartbeat,omitempty"`
	Progress    *Progress         `json:"progress,omitempty"`
	Usage       Usage             `json:"usage"`
	Warnings    []string          `json:"warnings,omitempty"`
	Vertical    bool              `json:"vertical"`
	HasAudio    bool              `json:"has_audio"`
	ASRProvider string            `json:"asr_provider,omitempty"`
	HookVoice   bool              `json:"hook_voice"`
	Layout      string            `json:"layout,omitempty"`
	Facecam     *media.Box        `json:"facecam,omitempty"`
	SrcW        int               `json:"src_w,omitempty"`
	SrcH        int               `json:"src_h,omitempty"`
}

func (m Manifest) Active() bool { return m.Status == "queued" || m.Status == "running" }
