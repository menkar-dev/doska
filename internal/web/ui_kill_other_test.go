//go:build ui && !windows

package web

import (
	"io"
	"os/exec"
)

// На Linux Chrome получает SIGKILL, когда умирает процесс теста (pdeathsig,
// ui_kill_linux_test.go); на macOS — только Browser.close и Kill в close().
func guardProcess(cmd *exec.Cmd) io.Closer { return nil }
