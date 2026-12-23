//go:build !pg

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func demoStateRows(t *testing.T, s *Store) (state string) {
	t.Helper()
	state, _, err := demoRead(context.Background(), s.DB)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// Пометку «поставить демо» получает только база, созданная с нуля: обновлённая с прошлой схемы — нет.
func TestDemoMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range len(migrations) - 1 {
		if err := applyMigration(ctx, conn, i, migrations[i]); err != nil {
			t.Fatal(i+1, err)
		}
	}
	conn.Close()
	db.Close()
	old, err := OpenStore(path, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if got := demoStateRows(t, old); got != "" {
		t.Fatalf("обновлённая база: %q", got)
	}

	fresh := filepath.Join(t.TempDir(), "new.db")
	for range 2 { // повторное открытие ничего не меняет
		s, err := OpenStore(fresh, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if got := demoStateRows(t, s); got != "pending" {
			t.Fatalf("новая база: %q", got)
		}
		s.Close()
	}
}
