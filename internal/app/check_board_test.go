package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

func TestBoardRefusesToStartBesideSQLite(t *testing.T) {
	open := func(sql ...string) string {
		s, err := store.OpenMem(t, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range sql {
			if _, err := s.DB.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		return store.PgURL(t, s)
	}
	bare := store.PgAdminURL(t)
	migrated := open(`DELETE FROM tasks`, `DELETE FROM projects`)
	full := open(`INSERT INTO projects (key, name, created_at, workflow_id) SELECT 'kept', 'Kept', now(), min(id) FROM workflows`)
	const silent = "postgres://nobody:x@127.0.0.1:1/none?sslmode=disable&connect_timeout=2"

	for _, c := range []struct {
		name, url string
		lite      bool
		want      string
	}{
		{"no url", "", false, "DATABASE_URL is not set"},
		{"no url beside a file", "", true, "sqlite-last"},
		{"new board", bare, false, ""},
		{"database never migrated", bare, true, "the Postgres database is empty"},
		{"database migrated and empty", migrated, true, "the Postgres database is empty"},
		{"a board that has moved", full, true, ""},
		{"a silent database is not an empty one", silent, true, "does not respond"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "taskboard.db")
			if c.lite {
				if err := os.WriteFile(path, []byte("board"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := checkBoard(context.Background(), c.url, path)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if b, err := os.ReadFile(path); c.lite && (err != nil || string(b) != "board") {
				t.Fatalf("the file was touched: %q, %v", b, err)
			}
		})
	}
}
