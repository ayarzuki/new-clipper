// Package worker starts a detached `new-clipper resume <job>` process that
// outlives the command (or agent tool call) that launched it.
package worker

import (
	"os"
	"os/exec"
	"path/filepath"
)

// TokenEnv carries the slot token from the launcher to the worker.
const TokenEnv = "CLIPPER_SLOT_TOKEN"

func Spawn(exe, workDir, jobID, token, fromStage string) (int, error) {
	logf, err := os.OpenFile(filepath.Join(workDir, jobID, "run.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer logf.Close()
	args := []string{"resume", jobID, "--work-dir", workDir}
	if fromStage != "" {
		args = append(args, "--from-stage", fromStage)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), TokenEnv+"="+token)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = detached()
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	return pid, cmd.Process.Release()
}
