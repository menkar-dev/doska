package sys

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Keychain — через системную утилиту: прямой вызов требует cgo, а программа собирается без него. Секрет уходит ей
// на стандартный ввод (security -i), в аргументах его не видно.

const (
	security       = "/usr/bin/security"
	errItemMissing = 44
)

func (s Secrets) loadSystem() ([]byte, error) {
	out, errOut, err := s.tool(nil, security, "find-generic-password", "-s", s.Target, "-a", "doska-runner", "-w")
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ee.ExitCode() == errItemMissing {
			return nil, ErrNoSecret
		}
		return nil, fmt.Errorf("%w: %s", ErrNoStore, firstLine(errOut))
	}
	if errors.Is(err, ErrNoStore) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoStore, err)
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
}

func (s Secrets) saveSystem(b []byte) error {
	_, _, err := s.tool(fmt.Appendf(nil, "add-generic-password -U -s '%s' -a doska-runner -w '%s'\n",
		s.Target, base64.StdEncoding.EncodeToString(b)), security, "-i")
	if errors.Is(err, ErrNoStore) {
		return err
	}
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNoStore, err)
	}
	// security -i отвечает успехом и на отказ отдельной команды.
	if got, err := s.loadSystem(); err != nil || !bytes.Equal(got, b) {
		return fmt.Errorf("%w: the keychain did not keep the credential", ErrNoStore)
	}
	return nil
}

func (s Secrets) deleteSystem() error {
	_, _, err := s.tool(nil, security, "delete-generic-password", "-s", s.Target, "-a", "doska-runner")
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == errItemMissing {
		return nil
	}
	return err
}
