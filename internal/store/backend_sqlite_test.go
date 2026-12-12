//go:build !pg

package store

import (
	"testing"
	"time"
)

const testBackendPG = false

// openMemSeeded — то же, но «Standard» остаётся таким, каким его оставили миграции (с переходами).
func openMemSeeded(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	return OpenStore(":memory:", archiveAfter)
}

// applyStandardStep прогоняет шаг миграции №26 на открытой базе.
func applyStandardStep(t testing.TB, s *Store) {
	t.Helper()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := standardWorkflowSQLite(tx); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
