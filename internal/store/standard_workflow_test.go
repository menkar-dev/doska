package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func stdDump(t testing.TB, db *sql.DB) string {
	t.Helper()
	var out []string
	rows, err := db.Query(`SELECT 'st ' || key || '|' || label || '|' || color || '|' || category || '|' || CAST(COALESCE(wip, 0) AS TEXT)
		|| '|' || CAST(pos AS TEXT) || '|' || CAST(CAST(waits_owner AS INTEGER) AS TEXT) || '|' || CAST(CAST(queue AS INTEGER) AS TEXT)
		FROM workflow_statuses WHERE workflow_id = 1 ORDER BY pos, key`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	rows.Close()
	rows, err = db.Query(`SELECT 'tr ' || from_key || '>' || to_key FROM workflow_transitions WHERE workflow_id = 1 ORDER BY from_key, to_key`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	rows.Close()
	return strings.Join(out, "\n")
}

func newPgURL(t *testing.T) string {
	t.Helper()
	ctx, raw := context.Background(), PgAdminURL(t)
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	name := PgRandName("tb_std_")
	_, err = admin.ExecContext(ctx, `CREATE DATABASE `+name)
	Must(t, err)
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	return PgDBURL(raw, name)
}

const presentStandard = `st to_do|To Do|#495057|backlog|0|0|0|0
st in_progress|In Progress|#3b5bdb|active|4|1|0|0
st review|Code Review|#0c8599|active|3|2|0|0
st qa|Testing|#5f3dc4|active|2|3|0|0
st waiting_owner|Waiting for Owner|#b54708|waiting|0|4|1|0
st done|Done|#2b8a3e|done|0|5|0|0
st cancelled|Won't Do|#adb5bd|cancelled|0|6|0|0
tr cancelled>to_do
tr done>to_do
tr in_progress>cancelled
tr in_progress>qa
tr in_progress>review
tr in_progress>to_do
tr in_progress>waiting_owner
tr qa>done
tr qa>to_do
tr qa>waiting_owner
tr review>qa
tr review>to_do
tr review>waiting_owner
tr to_do>cancelled
tr to_do>in_progress
tr waiting_owner>cancelled
tr waiting_owner>done
tr waiting_owner>in_progress
tr waiting_owner>qa
tr waiting_owner>review
tr waiting_owner>to_do`

func TestNewBoardStartsWithPresentStandard(t *testing.T) {
	s := OpenNewBoard(t)
	if got := stdDump(t, s.DB); got != presentStandard {
		t.Fatalf("a new board:\n%s", got)
	}
	Must(t, MigratePG(context.Background(), PgURL(t, s)))
	if got := stdDump(t, s.DB); got != presentStandard {
		t.Fatalf("the second start:\n%s", got)
	}
}
