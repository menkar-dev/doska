//go:build !windows && !darwin && !linux

package sys

import "errors"

func Install(string) error {
	return errors.New("no background service on this system: use doska-runner run")
}
func Remove() error { return nil }
