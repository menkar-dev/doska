// Package sys — то, что у каждой системы своё: хранилище секретов, дерево процессов, замок и автозапуск.
package sys

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Где лежит секрет программы.
const (
	StoreSystem = "system"
	StoreFile   = "file"
)

var (
	ErrNoSecret = errors.New("no saved credential: run doska-runner login")
	// ErrNoStore — системного хранилища здесь нет или оно закрыто.
	ErrNoStore = errors.New("the system credential store is not available")
)

// SecretMax — предел одной записи Credential Manager; одинаков для всех систем, чтобы настройка переносилась.
const SecretMax = 2560

// Secrets — одна запись с секретом программы.
type Secrets struct {
	Kind   string // StoreSystem или StoreFile
	Target string // имя записи в системном хранилище
	File   string
	Wait   time.Duration // сколько ждать ответа системного хранилища; 0 — недолго, как в фоне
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

// ReadPrivate читает файл с секретом и отказывает, если его может прочесть кто-то ещё.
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

// WritePrivate пишет файл, который читает только его владелец: права ставятся до содержимого, замена целиком.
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
	// В Windows файл на мгновение держит читатель или антивирус.
	for i := 0; ; i++ {
		if err = os.Rename(tmp, name); err == nil || i == 10 {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// firstLine — первая непустая строка вывода утилиты, для сообщения об ошибке.
func firstLine(b []byte) string {
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}
