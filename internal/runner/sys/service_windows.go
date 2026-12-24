package sys

import (
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Настоящая служба и задача планировщика «при входе» требуют администратора; раздел Run текущего пользователя — нет.
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func Install(exe string) error {
	if err := putRun(runKey, exe); err != nil {
		return err
	}
	return StartHidden(exe)
}

func Remove() error { return dropRun(runKey) }

func putRun(key, exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(serviceName, `"`+exe+`" start`)
}

func dropRun(key string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(serviceName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// StartHidden запускает сторожа без окна: он переживает закрытие этой консоли.
func StartHidden(exe string) error {
	c := exec.Command(exe, "keep")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
