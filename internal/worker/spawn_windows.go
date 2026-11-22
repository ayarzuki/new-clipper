//go:build windows

package worker

import "syscall"

const (
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
)

// detached gives the worker its own hidden console. Without one (the old
// DETACHED_PROCESS), every ffmpeg it starts opened a visible console window,
// and closing that window killed the step with 0xC000013A.
func detached() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: createNewProcessGroup | createNoWindow, HideWindow: true}
}
