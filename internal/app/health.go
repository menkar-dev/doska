package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/web"
)

const healthSecretEnv = "TASKBOARD_HEALTH_SECRET"

// healthSecretPath — куда сервис без заданного секрета кладёт сгенерированный: рядом с базой, где
// процесс заведомо может писать, а читает его только он сам (doska -health).
func healthSecretPath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "health.secret")
}

func newHealthSecret() string { return rand.Text() }

// writeSecret пишет файл заново: права прежнего не переживают перезапись.
func writeSecret(path, secret string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(secret)
	return errors.Join(err, f.Close())
}

// runHealth — doska -health: секрет из окружения или из файла работающего сервиса.
func runHealth() int {
	secret := os.Getenv(healthSecretEnv)
	if secret == "" {
		b, err := os.ReadFile(healthSecretPath(env("DB_PATH", "/data/taskboard.db")))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		secret = strings.TrimSpace(string(b))
	}
	req, err := web.HealthRequest(env("LISTEN_ADDR", ":8080"), web.ParseHosts(env("ALLOWED_HOSTS", defaultHosts)), secret)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	c := http.Client{Timeout: 3 * time.Second}
	r, err := c.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, r.Status)
		return 1
	}
	io.Copy(os.Stdout, io.LimitReader(r.Body, 64))
	return 0
}
