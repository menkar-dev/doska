//go:build !pg || ui

package store

import (
	"context"
	"testing"
	"time"
)

const testBackendPG = false

func openMemSeeded(t testing.TB, archiveAfter time.Duration) (*Store, error) {
	t.Helper()
	return OpenStore(":memory:", archiveAfter)
}

func applyStandardStep(t testing.TB, s *Store) {
	t.Helper()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := standardWorkflowSQLite(context.Background(), tx); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
