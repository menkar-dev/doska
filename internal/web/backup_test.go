package web

import (
	"bytes"
	"encoding/json"
	"html"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func TestBackupEndpoint(t *testing.T) {
	store.SkipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	st, dir := store.FileStore(t, 3)
	bk := store.NewBackups(st, dir, 14)
	h, err := newTestHandler(st, bk, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	if body := string(call(t, srv, "GET", "/healthz", nil, 200)); body != "ok\n" {
		t.Fatalf("healthz до копии: %q", body)
	}
	call(t, srv, "GET", "/api/admin/backup", nil, 405)

	var s store.BackupStatus
	if err := json.Unmarshal(call(t, srv, "POST", "/api/admin/backup", nil, 200), &s); err != nil {
		t.Fatal(err)
	}
	if !s.OK || s.Tasks == nil || *s.Tasks != 3 {
		t.Fatalf("ответ %+v", s)
	}
	if got := store.CountTasks(t, filepath.Join(dir, s.File)); got != 3 {
		t.Fatalf("в снимке %d задач", got)
	}

	// /healthz открыт всем: ни имени снимка, ни текста ошибки — только «ok».
	if body := string(call(t, srv, "GET", "/healthz", nil, 200)); body != "ok\n" {
		t.Fatalf("healthz: %q", body)
	}
	var sum struct {
		Open   int                 `json:"open_tasks"`
		Backup *store.BackupStatus `json:"backup"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/summary", nil, 200), &sum)
	if sum.Open != 3 || sum.Backup == nil || sum.Backup.File != s.File || !sum.Backup.OK {
		t.Fatalf("summary: %+v", sum)
	}
	if page := string(call(t, srv, "GET", "/", nil, 200)); !strings.Contains(page, s.File) {
		t.Fatal("в подвале доски нет последней копии")
	}
}

// Ошибка копии в подвале и API — на языке читателя и без путей сервера; исходная — в логе.
func TestBackupErrorLocalized(t *testing.T) {
	store.SkipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	st, dir := store.FileStore(t, 1)
	bk := store.NewBackups(st, dir, 14)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)
	bk.Now = func() time.Time { return now }
	h, err := newTestHandler(st, bk, Config{AllowedHosts: []string{"*"}})
	store.Must(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	get := func(lang, method, path string, want int) string {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
		resp, err := http.DefaultClient.Do(req)
		store.Must(t, err)
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
		}
		return html.UnescapeString(string(b))
	}
	check := func(what, key, raw string) {
		t.Helper()
		for _, lang := range i18n.Langs {
			text := i18n.Tr(lang, key)
			page := get(lang, "GET", "/", 200)
			_, foot, _ := strings.Cut(page, `<footer`)
			foot, _, _ = strings.Cut(foot, `</footer>`)
			sum := get(lang, "GET", "/api/v1/summary", 200)
			for where, body := range map[string]string{"подвал": foot, "summary": sum} {
				if !strings.Contains(body, text) {
					t.Errorf("%s, %s, %s: нет %q: %s", what, lang, where, text, body)
				}
				if strings.Contains(body, "backups") || strings.Contains(body, "mkdir") {
					t.Errorf("%s, %s, %s: исходная ошибка видна: %s", what, lang, where, body)
				}
			}
		}
		if !strings.Contains(buf.String(), raw) {
			t.Errorf("%s: в логе нет %q: %s", what, raw, buf.String())
		}
	}

	get("ru", "POST", "/api/v1/admin/backup", 200)
	if out := get("ru", "POST", "/api/v1/admin/backup", 500); !strings.Contains(out, i18n.Tr("ru", "err.backup.exists")) {
		t.Errorf("ответ на повтор: %s", out)
	}
	check("повтор", "err.backup.exists", "already exists")

	now = now.Add(time.Minute)
	store.Must(t, os.Rename(dir, dir+".old"))
	store.Must(t, os.WriteFile(dir, []byte("x"), 0o600))
	get("en", "POST", "/api/v1/admin/backup", 500)
	check("каталог занят файлом", "err.backup.write", dir)
}

func TestBackupEndpointWithoutBackups(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/admin/backup", nil, 404)
	if body := string(call(t, srv, "GET", "/healthz", nil, 200)); body != "ok\n" {
		t.Fatalf("healthz без копий: %q", body)
	}
}
