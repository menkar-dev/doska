package store

import (
	"context"
	"os"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(PgTestMain(m)) }

func applyStandardStep(t testing.TB, s *Store) {
	t.Helper()
	if _, err := s.DB.Exec(`DELETE FROM schema_version WHERE version >= 4`); err != nil {
		t.Fatal(err)
	}
	if err := MigratePG(context.Background(), PgURL(t, s)); err != nil {
		t.Fatal(err)
	}
}
