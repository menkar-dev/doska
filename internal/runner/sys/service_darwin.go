package sys

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

func plistFile() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", serviceName+".plist"), err
}

func domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

// Install включает агента launchd и запускает его; прав администратора не нужно.
func Install(exe string) error {
	name, err := plistFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(name, []byte(plistText(exe, os.Getenv("PATH"))), 0o644); err != nil {
		return err
	}
	exec.Command("launchctl", "bootout", domain()+"/"+serviceName).Run()
	// bootout возвращается раньше, чем прежний агент уйдёт, и до того bootstrap отказывает.
	for i := 0; ; i++ {
		out, err := exec.Command("launchctl", "bootstrap", domain(), name).CombinedOutput()
		if err == nil {
			return nil
		}
		if i == 20 {
			return fmt.Errorf("launchctl bootstrap: %w: %s", err, firstLine(out))
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// Remove останавливает агента launchd и убирает его.
func Remove() error {
	name, err := plistFile()
	if err != nil {
		return err
	}
	exec.Command("launchctl", "bootout", domain()+"/"+serviceName).Run()
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
