//go:build pg && !ui

package store

import (
	"context"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const testBackendPG = true

// applyStandardStep прогоняет шаг №4 миграций Postgres на открытой базе: версия
// схемы отматывается на шаг назад, и migratePG накатывает его заново — как на живой
// базе.
func applyStandardStep(t testing.TB, s *Store) {
	t.Helper()
	u, ok := pgURLs.Load(s)
	if !ok {
		t.Fatal("доска открыта не через openMem")
	}
	if _, err := s.DB.Exec(`DELETE FROM schema_version WHERE version >= 4`); err != nil {
		t.Fatal(err)
	}
	if err := MigratePG(context.Background(), u.(string)); err != nil {
		t.Fatal(err)
	}
}
