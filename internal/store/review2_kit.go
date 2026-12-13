//go:build testkit

package store

import (
	"database/sql"
	"testing"
)

func Ptr(s string) *string { return &s }

func MustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
