//go:build !prod

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// FileStore — настоящая база в файле и в WAL, как в контейнере: VACUUM INTO
// из :memory: проверял бы не то.
func FileStore(t *testing.T, tasks int) (*Store, string) {
	SkipPG(t, "файл SQLite")
	t.Helper()
	dir := t.TempDir()
	st, err := OpenFile(t, filepath.Join(dir, "taskboard.db"), 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for i := 0; i < tasks; i++ {
		Mk(t, st, "задача "+string(rune('A'+i)))
	}
	return st, filepath.Join(dir, "backups")
}

func CountTasks(t *testing.T, path string) int {
	ctx := context.Background()
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ok string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Fatalf("integrity_check снимка: %q, %v", ok, err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM tasks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
