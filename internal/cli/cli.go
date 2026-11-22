// Package cli is the agent-facing command line: every command prints exactly
// one JSON object on stdout, logs progress on stderr, and exits with a code
// from apperr.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/ayarzuki/new-clipper/internal/apperr"
	"github.com/ayarzuki/new-clipper/internal/config"
	"github.com/ayarzuki/new-clipper/internal/report"
	"github.com/ayarzuki/new-clipper/internal/worker"
)

var Version = "dev"

// Spawn starts the detached worker; tests replace it.
var Spawn = worker.Spawn

type env struct {
	cfg            config.Config
	stdout, stderr io.Writer
}

func (e env) emit(v any) {
	b, _ := json.Marshal(v)
	fmt.Fprintln(e.stdout, string(b))
}

// fail prints the error object and returns its exit code.
func (e env) fail(jobID string, err error) int {
	e.emit(report.Error(jobID, err))
	return apperr.ExitCode(err)
}

const usage = "usage: new-clipper <run|start|status|wait|resume|list|clean|templates|doctor|serve|version> [args]"

var commands = map[string]func(env, []string) int{}

func init() {
	commands["run"] = cmdRun
	commands["start"] = cmdStart
	commands["resume"] = cmdResume
	commands["status"] = cmdStatus
	commands["wait"] = cmdWait
	commands["list"] = cmdList
	commands["clean"] = cmdClean
	commands["templates"] = cmdTemplates
	commands["version"] = cmdVersion
	commands["serve"] = cmdServe
	commands["doctor"] = cmdDoctor
}

func Main(args []string, stdout, stderr io.Writer) int {
	e := env{cfg: config.FromEnv(), stdout: stdout, stderr: stderr}
	if len(args) == 0 {
		return e.fail("", apperr.New(apperr.BadInput, usage))
	}
	cmd, ok := commands[args[0]]
	if !ok {
		return e.fail("", apperr.New(apperr.BadInput, "unknown command %q; %s", args[0], usage))
	}
	return cmd(e, args[1:])
}

func exe() string {
	p, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return p
}
