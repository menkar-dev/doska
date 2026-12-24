package sys

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
)

// Secret Service — через secret-tool (пакет libsecret-tools): секрет идёт на стандартный ввод. Нет утилиты или
// сеанса D-Bus — нет и хранилища, login тогда кладёт секрет в файл владельца.

func (s Secrets) secretTool(in []byte, args ...string) ([]byte, []byte, error) {
	p, err := exec.LookPath("secret-tool")
	if err != nil {
		return nil, nil, fmt.Errorf("%w: secret-tool is not installed", ErrNoStore)
	}
	return s.tool(in, p, args...)
}

func (s Secrets) loadSystem() ([]byte, error) {
	out, errOut, err := s.secretTool(nil, "lookup", "service", s.Target)
	if errors.Is(err, ErrNoStore) {
		return nil, err
	}
	if msg := firstLine(errOut); err != nil && msg != "" {
		return nil, fmt.Errorf("%w: %s", ErrNoStore, msg)
	}
	if err != nil || len(out) == 0 {
		return nil, ErrNoSecret
	}
	return bytes.TrimRight(out, "\n"), nil
}

func (s Secrets) saveSystem(b []byte) error {
	_, errOut, err := s.secretTool(b, "store", "--label=Doska runner", "service", s.Target)
	if err == nil || errors.Is(err, ErrNoStore) {
		return err
	}
	return fmt.Errorf("%w: %s", ErrNoStore, firstLine(errOut))
}

func (s Secrets) deleteSystem() error {
	_, _, err := s.secretTool(nil, "clear", "service", s.Target)
	var ee *exec.ExitError
	if errors.As(err, &ee) { // нечего удалять
		return nil
	}
	return err
}
