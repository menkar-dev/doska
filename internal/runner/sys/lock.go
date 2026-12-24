package sys

import (
	"errors"
	"os"
)

// ErrLocked — программа с этой папкой уже работает.
var ErrLocked = errors.New("doska-runner is already running")

// Lock держит папку за одним процессом, пока файл не закрыт; со смертью процесса замок снимает система.
func Lock(name string) (*os.File, error) {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		f.Close()
		return nil, ErrLocked
	}
	return f, nil
}
