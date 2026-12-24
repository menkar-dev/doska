//go:build !windows

package sys

import (
	"fmt"
	"os"
)

func makePrivate(name string) error { return os.Chmod(name, 0o600) }

func checkPrivate(name string) error {
	fi, err := os.Stat(name)
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is open to other users: chmod 600 it", name)
	}
	return nil
}
