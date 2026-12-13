//go:build testkit

package store

import (
	"context"
	"database/sql"
	"testing"
)

// MigrateTo собирает базу на схеме №n — как её оставил бы старый бинарь.
func MigrateTo(t *testing.T, path string, n int) *sql.DB {
	SkipPG(t, "файл SQLite")
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := applyMigration(ctx, conn, i, migrations[i]); err != nil {
			t.Fatal(err)
		}
	}
	conn.Close()
	return db
}
