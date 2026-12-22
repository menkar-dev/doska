//go:build pg && !ui

package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Метку переноса ставит только настоящий перенос: пробный прогон и сверка файл SQLite рабочим оставляют.
func TestImportMarksSQLiteAsMoved(t *testing.T) {
	ctx := context.Background()
	raw := store.PgAdminURL(t)
	tpl, admin, err := store.PgTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	name := store.PgRandName("tb_e_")
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name+` TEMPLATE `+tpl); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	t.Setenv("MIGRATE_DATABASE_URL", store.PgDBURL(raw, name))

	path := filepath.Join(t.TempDir(), "board.db")
	s, err := store.OpenStore(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	if rc := runImport(path, "", true, false); rc != 0 {
		t.Fatalf("пробный прогон: код %d", rc)
	}
	if _, moved := movedToPostgres(path); moved {
		t.Fatal("пробный прогон поставил метку")
	}
	if rc := runImport(path, "", false, false); rc != 0 {
		t.Fatalf("перенос: код %d", rc)
	}
	if _, moved := movedToPostgres(path); !moved {
		t.Fatal("перенос не поставил метку")
	}
	if rc := runImport("", path, false, false); rc != 0 {
		t.Fatalf("сверка: код %d", rc)
	}
}
