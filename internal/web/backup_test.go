package web

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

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

func TestBackupEndpointWithoutBackups(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/admin/backup", nil, 404)
	if body := string(call(t, srv, "GET", "/healthz", nil, 200)); body != "ok\n" {
		t.Fatalf("healthz без копий: %q", body)
	}
}
