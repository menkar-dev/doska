//go:build ui && linux

package main

import (
	"os/exec"
	"syscall"
)

func prepareKill(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
