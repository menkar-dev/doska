//go:build !prod

package store

import (
	"context"
	_ "embed"
	"testing"
	"time"
)

// The standard process of 0.9–0.11, with a queue. PgTestMain puts it in the place of the present one: the tests of a
// board with a queue go on with it.
//
//go:embed testdata/previous_standard_workflow.json
var previousStandardJSON []byte

var presentStandardJSON = standardWorkflowJSON

// PresentStandard makes databases created in this test start with the process this version ships.
func PresentStandard(t testing.TB) {
	t.Helper()
	// the template of the other tests is made first, with the previous one
	if _, _, err := PgTemplate(PgAdminURL(t)); err != nil {
		t.Fatalf("template database: %v", err)
	}
	was := standardWorkflowJSON
	standardWorkflowJSON = presentStandardJSON
	t.Cleanup(func() { standardWorkflowJSON = was })
}

// OpenNewBoard opens a board as this version creates it, with the transitions of its process.
func OpenNewBoard(t testing.TB) *Store {
	t.Helper()
	PresentStandard(t)
	raw := PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	name := PgRandName("tb_new_")
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatalf("CREATE DATABASE: %v", err)
	}
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	if err := MigratePG(ctx, PgDBURL(raw, name)); err != nil {
		t.Fatal(err)
	}
	s, err := OpenPG(PgDBURL(raw, name), 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	pgURLs.Store(s, PgDBURL(raw, name))
	t.Cleanup(func() { s.Close(); pgURLs.Delete(s) })
	return s
}
