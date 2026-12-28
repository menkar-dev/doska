package sys

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	StoreSystem = "system"
	StoreFile   = "file"
)

var (
	ErrNoSecret = errors.New("no saved credential: run doska-runner login")
	ErrNoStore  = errors.New("the system credential store is not available")
)

const SecretMax = 2560

type Secrets struct {
	Kind   string
	Target string
	File   string
	Wait   time.Duration
}

func (s Secrets) Load() ([]byte, error) {
	if s.Kind == StoreFile {
		b, err := ReadPrivate(s.File)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoSecret
		}
		return b, err
	}
	return s.loadSystem()
}

func ReadPrivate(name string) ([]byte, error) {
	b, err := os.ReadFile(name)
	if err == nil {
		err = checkPrivate(name)
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (s Secrets) Save(b []byte) error {
	if len(b) > SecretMax {
		return errors.New("the credential is too long to store")
	}
	if s.Kind == StoreFile {
		return WritePrivate(s.File, b)
	}
	return s.saveSystem(b)
}

func (s Secrets) Delete() error {
	if s.Kind == StoreFile {
		if err := os.Remove(s.File); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return s.deleteSystem()
}

func WritePrivate(name string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+"-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = makePrivate(tmp); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	for i := 0; ; i++ {
		if err = os.Rename(tmp, name); err == nil || i == 10 {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func firstLine(b []byte) string {
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}
