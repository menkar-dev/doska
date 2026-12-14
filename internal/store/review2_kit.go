//go:build !prod

package store

import (
	"context"
	"database/sql"
	"testing"
)

func Ptr(s string) *string { return &s }

func MustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	ctx := context.Background()
	t.Helper()
	if _, err := db.ExecContext(ctx, q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
