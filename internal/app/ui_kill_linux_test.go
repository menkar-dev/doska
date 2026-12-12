//go:build ui && linux

package app

import (
	"os/exec"
	"syscall"
)

func prepareKill(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
