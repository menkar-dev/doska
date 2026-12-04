package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fileStore — настоящая база в файле и в WAL, как в контейнере: VACUUM INTO
// из :memory: проверял бы не то.
func fileStore(t *testing.T, tasks int) (*Store, string) {
	skipPG(t, "файл SQLite")
	t.Helper()
	dir := t.TempDir()
	st, err := openFile(t, filepath.Join(dir, "taskboard.db"), 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for i := 0; i < tasks; i++ {
		mk(t, st, "задача "+string(rune('A'+i)))
	}
	return st, filepath.Join(dir, "backups")
}

func countTasks(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ok string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Fatalf("integrity_check снимка: %q, %v", ok, err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM tasks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBackupSnapshotHasSameTasks(t *testing.T) {
	skipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	st, dir := fileStore(t, 7)
	bk := NewBackups(st, dir, 14)
	if bk.Status() != nil {
		t.Fatal("статус до первой копии должен быть пуст")
	}
	s, err := bk.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !s.OK || s.Tasks == nil || *s.Tasks != 7 || s.Kept != 1 || s.LastOK == "" {
		t.Fatalf("статус %+v", s)
	}
	path := filepath.Join(dir, s.File)
	if got := countTasks(t, path); got != 7 {
		t.Fatalf("в снимке %d задач, ждали 7", got)
	}
	// Снимок — один самодостаточный файл: ни журнала, ни временного остатка.
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Fatalf("в каталоге копий %v, ждали только %s", names, s.File)
	}
	// База после снимка живёт дальше, а снимок от неё уже не зависит.
	mk(t, st, "после снимка")
	if got := countTasks(t, path); got != 7 {
		t.Fatalf("снимок изменился вслед за базой: %d", got)
	}
	// Новый процесс берёт статус из лежащего снимка.
	if s2 := NewBackups(st, dir, 14).Status(); s2 == nil || s2.File != s.File || !s2.OK {
		t.Fatalf("статус после перезапуска %+v", s2)
	}
}

func TestBackupRotation(t *testing.T) {
	skipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	st, dir := fileStore(t, 2)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	// Чужое в каталоге ротация не трогает, недописанный остаток — тоже не снимок.
	for _, f := range []string{"notes.txt", "taskboard-manual.db", "taskboard-20200101-000000.db.tmp"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o640)
	}
	bk := NewBackups(st, dir, 3)
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.Local)
	bk.now = func() time.Time { return now }
	var made []string
	for i := 0; i < 5; i++ {
		s, err := bk.Run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, s.File)
		now = now.Add(24 * time.Hour)
	}
	names, err := bk.list()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, ",") != strings.Join(made[2:], ",") {
		t.Fatalf("остались %v, ждали три свежих %v", names, made[2:])
	}
	if s := bk.Status(); s.Kept != 3 || s.File != made[4] {
		t.Fatalf("статус %+v", s)
	}
	for _, f := range []string{"notes.txt", "taskboard-manual.db", "taskboard-20200101-000000.db.tmp"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("ротация тронула чужой %s: %v", f, err)
		}
	}
	// Тот же штамп второй раз — ошибка в статусе, прежний снимок цел.
	now = now.Add(-24 * time.Hour)
	if _, err := bk.Run(context.Background()); err == nil {
		t.Fatal("повтор в ту же секунду должен быть ошибкой")
	}
	if s := bk.Status(); s.OK || s.Error == "" || s.LastOK == "" {
		t.Fatalf("статус после ошибки %+v", s)
	}
	if got := countTasks(t, filepath.Join(dir, made[4])); got != 2 {
		t.Fatalf("в снимке %d задач", got)
	}
}

func TestBackupEndpoint(t *testing.T) {
	skipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	st, dir := fileStore(t, 3)
	bk := NewBackups(st, dir, 14)
	h, err := newHandler(st, bk, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	if body := string(call(t, srv, "GET", "/healthz", nil, 200)); body != "ok\n" {
		t.Fatalf("healthz до копии: %q", body)
	}
	call(t, srv, "GET", "/api/admin/backup", nil, 405)

	var s BackupStatus
	if err := json.Unmarshal(call(t, srv, "POST", "/api/admin/backup", nil, 200), &s); err != nil {
		t.Fatal(err)
	}
	if !s.OK || s.Tasks == nil || *s.Tasks != 3 {
		t.Fatalf("ответ %+v", s)
	}
	if got := countTasks(t, filepath.Join(dir, s.File)); got != 3 {
		t.Fatalf("в снимке %d задач", got)
	}

	// /healthz открыт всем: ни имени снимка, ни текста ошибки — только «ok».
	if body := string(call(t, srv, "GET", "/healthz", nil, 200)); body != "ok\n" {
		t.Fatalf("healthz: %q", body)
	}
	var sum struct {
		Open   int           `json:"open_tasks"`
		Backup *BackupStatus `json:"backup"`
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
