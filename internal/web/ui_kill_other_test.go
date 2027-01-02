//go:build ui && !windows

package web

import (
	"io"
	"os/exec"
)

// Linux uses SIGKILL by pdeathsig (ui_kill_linux_test.go); macOS has only close().
func guardProcess(cmd *exec.Cmd) io.Closer { return nil }
