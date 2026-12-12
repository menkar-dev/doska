package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupSnapshotHasSameTasks(t *testing.T) {
	SkipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	st, dir := FileStore(t, 7)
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
	if got := CountTasks(t, path); got != 7 {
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
	Mk(t, st, "после снимка")
	if got := CountTasks(t, path); got != 7 {
		t.Fatalf("снимок изменился вслед за базой: %d", got)
	}
	// Новый процесс берёт статус из лежащего снимка.
	if s2 := NewBackups(st, dir, 14).Status(); s2 == nil || s2.File != s.File || !s2.OK {
		t.Fatalf("статус после перезапуска %+v", s2)
	}
}

func TestBackupRotation(t *testing.T) {
	SkipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	st, dir := FileStore(t, 2)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	// Чужое в каталоге ротация не трогает, недописанный остаток — тоже не снимок.
	for _, f := range []string{"notes.txt", "taskboard-manual.db", "taskboard-20200101-000000.db.tmp"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o640)
	}
	bk := NewBackups(st, dir, 3)
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.Local)
	bk.Now = func() time.Time { return now }
	var made []string
	for i := 0; i < 5; i++ {
		s, err := bk.Run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, s.File)
		now = now.Add(24 * time.Hour)
	}
	names, err := bk.List()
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
	if got := CountTasks(t, filepath.Join(dir, made[4])); got != 2 {
		t.Fatalf("в снимке %d задач", got)
	}
}
