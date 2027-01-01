package store

import (
	"context"
	"errors"
	"testing"
)

func TestPgNewerSchemaIsRefused(t *testing.T) {
	s, err := OpenMem(t, 0)
	Must(t, err)
	url := PgURL(t, s)
	MustExec(t, s.DB, `INSERT INTO schema_version(version) VALUES (?)`, len(PgMigrations)+1)
	if _, err := OpenPG(url, 0); !errors.Is(err, ErrNewerSchema) {
		t.Errorf("open: %v", err)
	}
	if err := MigratePG(context.Background(), url); !errors.Is(err, ErrNewerSchema) {
		t.Errorf("migrate: %v", err)
	}
}
