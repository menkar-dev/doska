//go:build !pg

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationReadyMatrix(t *testing.T) {
	for name, check := range map[string]func(*testing.T, *sql.DB, func() *sql.DB, func()){"rights": checkReadyUpgrade, "taken": checkReadyTaken} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "old.db")
			db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
			Must(t, err)
			conn, err := db.Conn(ctx)
			Must(t, err)
			for i := range 48 { // the state before migration 49
				Must(t, applyMigration(ctx, conn, i, migrations[i]))
			}
			conn.Close()
			var s *Store
			check(t, db, func() *sql.DB {
				Must(t, db.Close())
				s, err = OpenStore(path, time.Hour)
				Must(t, err)
				t.Cleanup(func() { s.Close() })
				return s.DB
			}, func() {
				tx, err := s.DB.BeginTx(ctx, nil)
				Must(t, err)
				Must(t, migrateReadyMatrixSQLite(ctx, tx))
				Must(t, tx.Commit())
			})
		})
	}
}
