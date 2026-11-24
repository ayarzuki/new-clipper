package cli

import (
	"flag"
	"io"
	"time"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/config"
)

// ParseInterspersed lets flags follow positional arguments
// (`run <url> --lang id`), which the flag package alone stops at.
func ParseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, apperr.New(apperr.BadInput, "%v", err)
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos, args = append(pos, args[0]), args[1:]
	}
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

type runFlags struct {
	fake                                                 bool
	jobID, asr, lang, template, hookVoice, voice, cookie string
	fromStage, workDir, layout, facecam, captions        string
	targetLen, maxClips                                  int
}

func addWorkDir(fs *flag.FlagSet, cfg config.Config) *string {
	return fs.String("work-dir", cfg.WorkDir, "job workspace directory")
}

func addRunFlags(fs *flag.FlagSet, cfg config.Config) *runFlags {
	f := &runFlags{}
	fs.BoolVar(&f.fake, "fake", false, "offline deterministic pipeline")
	fs.StringVar(&f.jobID, "job-id", "", "explicit job id")
	fs.StringVar(&f.asr, "asr", "auto", "auto, fish, groq or local")
	fs.StringVar(&f.lang, "lang", "", "language hint (ISO 639-1)")
	fs.StringVar(&f.template, "template", "karaoke-classic", "caption template id")
	fs.IntVar(&f.targetLen, "target-len", 45, "target clip length in seconds")
	fs.IntVar(&f.maxClips, "max-clips", 10, "maximum clips")
	fs.StringVar(&f.hookVoice, "hook-voice", "auto", "auto, on or off")
	fs.StringVar(&f.voice, "voice", cfg.FishVoiceID, "Fish voice id")
	fs.StringVar(&f.cookie, "cookies", cfg.YtdlpCookies, "yt-dlp cookies file")
	fs.StringVar(&f.fromStage, "from-stage", "", "force redo from this stage")
	fs.StringVar(&f.layout, "layout", "auto", "auto, split (gameplay top, facecam bottom) or center")
	fs.StringVar(&f.facecam, "facecam", "", "facecam box x,y,w,h in pixels or fractions (forces split)")
	fs.StringVar(&f.captions, "captions", "auto", "auto, streamer (only the streamer's voice) or all")
	fs.StringVar(&f.workDir, "work-dir", cfg.WorkDir, "job workspace directory")
	return f
}

var pollInterval = 2 * time.Second
