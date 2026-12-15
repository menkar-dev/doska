//go:build pg && !ui

package store

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Шаг Postgres идёт тем же путём, что в эксплуатации: через pgx, а проверка DML-ролью показывает,
// что ему не нужны права владельца схемы.
func TestPGClosedTailsStepUnderAppRole(t *testing.T) {
	w := LegacyFirstBlin(t, true)
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := pgURLs.Load(w.S)
	owner, _ := url.Parse(u.(string))
	const pass = "app-role-tails-pass"
	if _, err := admin.Exec(`ALTER ROLE taskboard_app LOGIN PASSWORD '` + pass + `'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(`ALTER ROLE taskboard_app NOLOGIN PASSWORD NULL`) })
	owner.User = url.UserPassword("taskboard_app", pass)

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, owner.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := restoreClosedTailsPG(ctx, tx); err != nil {
		tx.Rollback(ctx)
		t.Fatalf("шаг под ролью с DML: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	m := w.Members(t)
	if len(m) != 128 {
		t.Fatalf("состав %d, ждали 128 (удалённый хвост не восстановить)", len(m))
	}
	for _, id := range w.Tail {
		if !strings.HasPrefix(m[id], "13/") {
			t.Errorf("хвост #%d: %s", id, m[id])
		}
	}
	if n := w.Run(t); n != 0 { // второй проход — уже через database/sql
		t.Fatalf("повторный запуск добавил %d", n)
	}
}

// Миграция из списка: версия отматывается, migratePG накатывает шаг заново — данные те же.
func TestPGClosedTailsMigrationListed(t *testing.T) {
	w := LegacyFirstBlin(t, false)
	u, _ := pgURLs.Load(w.S)
	last := 0
	for i, m := range PgMigrations {
		if m == pgGoStep+"closed-sprint-tails" {
			last = i + 1
		}
	}
	if last == 0 {
		t.Fatal("шага closed-sprint-tails нет в списке миграций")
	}
	if _, err := w.S.DB.Exec(`DELETE FROM schema_version WHERE version >= ?`, last); err != nil {
		t.Fatal(err)
	}
	if err := MigratePG(context.Background(), u.(string)); err != nil {
		t.Fatal(err)
	}
	hs, err := w.S.HistSummary(context.Background(), w.Sp.ID)
	if err != nil || hs.Points != 334 || hs.DonePoints != 243 || hs.Done != 121 {
		t.Fatalf("после шага: %v %+v", err, hs)
	}
}
