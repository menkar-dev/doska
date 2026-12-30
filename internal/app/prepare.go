package app

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// prepare fills the volumes compose.yaml shares between its services, under root: the two database passwords and the
// backup scripts. A password given in the environment wins, else the one already there stays, else a random one is made.
func prepare(root string, getenv func(string) string) error {
	for _, p := range []struct{ dir, key string }{
		{"secrets/owner", "POSTGRES_PASSWORD"},
		{"secrets/app", "TASKBOARD_APP_PASSWORD"},
	} {
		file := filepath.Join(root, p.dir, "password")
		pw := getenv(p.key)
		if pw == "" {
			b, err := os.ReadFile(file)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if pw = string(b); pw == "" {
				pw = rand.Text()
			}
		}
		// group 0 reads: the postgres image's clients run as root without CAP_DAC_OVERRIDE
		if err := replaceFile(file, []byte(pw), 0o440); err != nil {
			return err
		}
		if p.key == "POSTGRES_PASSWORD" {
			// libpq ignores a passfile that anyone but the file owner can read
			line := "*:*:*:taskboard_owner:" + strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(pw) + "\n"
			if err := replaceFile(filepath.Join(root, p.dir, "pgpass"), []byte(line), 0o400); err != nil {
				return err
			}
		}
	}
	for _, name := range []string{"pg-backup.sh", "pg-second.sh"} {
		script, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return err
		}
		if err := replaceFile(filepath.Join(root, "tools", name), script, 0o444); err != nil {
			return err
		}
	}
	return nil
}

// replaceFile leaves an identical file alone and never shows a half-written one.
func replaceFile(path string, data []byte, mode fs.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// withPassword puts the password kept in file into a postgres:// URL that carries none.
func withPassword(dbURL, file string) (string, error) {
	u, err := url.Parse(dbURL)
	if file == "" || err != nil || u.User == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return dbURL, nil
	}
	if _, set := u.User.Password(); set {
		return dbURL, nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("database password: %w", err)
	}
	u.User = url.UserPassword(u.User.Username(), strings.TrimRight(string(b), "\r\n"))
	return u.String(), nil
}
