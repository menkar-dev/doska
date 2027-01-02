package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

func writeBackupTime(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func unixLine(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) + "\n" }

func TestBackupWatch(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		name, file string // "" — no file
		uptime     time.Duration
		late, at   bool
	}{
		{"fresh", unixLine(start.Add(-25 * time.Hour)), 0, false, true},
		{"late at once", unixLine(start.Add(-27 * time.Hour)), 0, true, true},
		{"none on a first start", "", 59 * time.Minute, false, false},
		{"none after an hour", "", time.Hour, true, false},
		{"empty", "\n", time.Hour, true, false},
		{"garbage", "yesterday", time.Hour, true, false},
		{"negative", "-5", time.Hour, true, false},
		{"too long", strings.Repeat("1", 100), time.Hour, true, false},
		{"future", unixLine(start.Add(48 * time.Hour)), time.Hour, true, false},
	} {
		path := filepath.Join(t.TempDir(), "last-backup")
		if c.file != "" {
			writeBackupTime(t, path, c.file)
		}
		now := start
		w := newBackupWatch(path, func() time.Time { return now })
		now = start.Add(c.uptime)
		if last, late := w.state(); late != c.late || !last.IsZero() != c.at {
			t.Errorf("%s: last %v, late %v", c.name, last, late)
		}
	}

	if _, late := newBackupWatch("", nil).state(); late {
		t.Error("an empty path must turn the check off")
	}
	dir := t.TempDir()
	now := start
	w := newBackupWatch(dir, func() time.Time { return now })
	now = start.Add(time.Hour)
	if _, late := w.state(); !late {
		t.Error("a folder in place of the file counts as none")
	}
}

func TestBackupWatchReadsOnceAMinute(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	path := filepath.Join(t.TempDir(), "last-backup")
	writeBackupTime(t, path, unixLine(now))
	w := newBackupWatch(path, func() time.Time { return now })
	w.state()
	writeBackupTime(t, path, unixLine(now.Add(-48*time.Hour)))
	now = now.Add(59 * time.Second)
	if _, late := w.state(); late {
		t.Fatal("read again within a minute")
	}
	now = now.Add(time.Second)
	if _, late := w.state(); !late {
		t.Fatal("not read again after a minute")
	}
}

func TestBackupBannerAndHealth(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, store.UserInput{Username: "bob", Password: "bobs-password-1"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "last-backup")
	writeBackupTime(t, path, unixLine(time.Now()))
	second := filepath.Join(t.TempDir(), "last-second")
	writeBackupTime(t, second, unixLine(time.Now()))
	now := time.Now()
	h, err := newEnrollingHandler(st, Config{AllowedHosts: []string{"*"}, HealthSecret: testHealthSecret,
		SecondStateFile: second, BackupStateFile: path, now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	owner, bob := mustLogin(t, srv, "owner", "owner-password-1"), mustLogin(t, srv, "bob", "bobs-password-1")

	send := func(req *http.Request) (*http.Response, string) {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, string(body)
	}
	page := func(s *sess, url, lang string) string {
		req, _ := http.NewRequest("GET", srv.URL+url, nil)
		req.AddCookie(s.cookie)
		req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
		resp, body := send(req)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", url, resp.StatusCode)
		}
		return body
	}
	health := func() string {
		req, _ := http.NewRequest("GET", srv.URL+"/healthz", nil)
		req.Header.Set(healthHeader, testHealthSecret)
		resp, body := send(req)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("healthz: %d", resp.StatusCode)
		}
		return body
	}
	const banner = `docs/setup.md#backups`

	if strings.Contains(page(owner, "/", "en"), banner) || health() != "ok\n" {
		t.Fatal("a fresh copy must show nothing")
	}
	writeBackupTime(t, path, unixLine(time.Now().Add(-30*time.Hour)))
	now = now.Add(time.Minute)
	for _, url := range []string{"/", "/backlog", "/sprints", "/reports", "/settings", "/account", "/inbox"} {
		if body := page(owner, url, "en"); !strings.Contains(body, banner) || !strings.Contains(body, "the last one was made") {
			t.Errorf("%s: no banner", url)
		}
		if url != "/settings" && strings.Contains(page(bob, url, "en"), banner) {
			t.Errorf("%s: a banner for a plain user", url)
		}
	}
	if body := page(owner, "/", "ru"); !strings.Contains(body, "setup.ru.md#") || !strings.Contains(body, "последняя сделана") {
		t.Error("no Russian banner")
	}
	if got := health(); got != "ok\nbackup: late\n" {
		t.Errorf("healthz: %q", got)
	}
	const banner2 = `docs/setup.md#a-second-place-for-the-copies`
	if strings.Contains(page(owner, "/", "en"), banner2) {
		t.Fatal("a banner for a fresh second place")
	}
	// The sender writes 0 for a backup it never sent.
	writeBackupTime(t, second, "0\n")
	writeBackupTime(t, path, unixLine(time.Now()))
	now = now.Add(2 * time.Hour)
	if body := page(owner, "/", "en"); !strings.Contains(body, banner2) || !strings.Contains(body, "has no copy yet") || strings.Contains(body, banner) {
		t.Error("no banner of an empty second place, or the local one with it")
	}
	if strings.Contains(page(bob, "/", "en"), banner2) {
		t.Error("a banner of the second place for a plain user")
	}
	if got := health(); got != "ok\nsecond backup: late\n" {
		t.Errorf("healthz: %q", got)
	}
	writeBackupTime(t, second, "key\n")
	now = now.Add(time.Minute)
	if body := page(owner, "/", "en"); !strings.Contains(body, "made for another key") {
		t.Error("no banner of another key")
	}
	writeBackupTime(t, second, unixLine(time.Now().Add(-30*time.Hour)))
	now = now.Add(time.Minute)
	if body := page(owner, "/", "ru"); !strings.Contains(body, "Копии во втором месте запаздывают") {
		t.Error("no Russian banner of the second place")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if body := page(owner, "/", "en"); !strings.Contains(body, "No backup of the board yet") {
		t.Error("no banner without any copy")
	}
}
