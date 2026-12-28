package sys

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

func unitFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "systemd", "user", serviceName+".service"), err
}

func systemctl(args ...string) error {
	if out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl --user %s: %w: %s", args[0], err, firstLine(out))
	}
	return nil
}

func Install(exe string) error {
	name, err := unitFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(name, []byte(unitText(exe, os.Getenv("PATH"))), 0o644); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	return systemctl("enable", "--now", serviceName)
}

func Remove() error {
	name, err := unitFile()
	if err != nil {
		return err
	}
	if _, err := os.Stat(name); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := systemctl("disable", "--now", serviceName); err != nil {
		return err
	}
	if err := os.Remove(name); err != nil {
		return err
	}
	return systemctl("daemon-reload")
}
