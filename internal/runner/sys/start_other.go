//go:build !windows

package sys

import "errors"

func StartHidden(string) error { return errors.New("use doska-runner run or install") }
