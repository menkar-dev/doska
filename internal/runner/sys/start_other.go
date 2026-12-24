//go:build !windows

package sys

import "errors"

// StartHidden нужен только Windows: в остальных системах программу держит systemd или launchd.
func StartHidden(string) error { return errors.New("use doska-runner run or install") }
