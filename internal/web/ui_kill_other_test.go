//go:build ui && !windows

package web

import (
	"io"
	"os/exec"
)

// На Linux — SIGKILL по pdeathsig (ui_kill_linux_test.go); на macOS — только close().
func guardProcess(cmd *exec.Cmd) io.Closer { return nil }
