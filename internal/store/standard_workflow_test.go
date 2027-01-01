package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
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

func stdVerify(t testing.TB, s *Store) {
	t.Helper()
	tx := pgxTx(t, s)
	// an open transaction would block the next migration of the same test
	defer tx.Rollback(context.Background())
	if err := verifyStandardWorkflow(pgxRunner{context.Background(), tx}); err != nil {
		t.Fatal(err)
	}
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

func dumpURL(t *testing.T, url string) string {
	t.Helper()
	db, err := openPGDB(url)
	Must(t, err)
	defer db.Close()
	return stdDump(t, db)
}

// the migrations stop before the step of the standard process, as a start that was cut short
func migrateToSeed(t *testing.T, url string) {
	t.Helper()
	const step = pgGoStep + "standard-workflow"
	was := pgGoSteps[step]
	pgGoSteps[step] = func(context.Context, pgx.Tx) error { return errors.New("cut short") }
	defer func() { pgGoSteps[step] = was }()
	if err := MigratePG(context.Background(), url); err == nil {
		t.Fatal("the step was not reached")
	}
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
	stdVerify(t, s)
	if got := stdDump(t, s.DB); got != presentStandard {
		t.Fatalf("a new board:\n%s", got)
	}
	Must(t, MigratePG(context.Background(), PgURL(t, s)))
	if got := stdDump(t, s.DB); got != presentStandard {
		t.Fatalf("the second start:\n%s", got)
	}
}

func TestNewBoardCutShortGoesOnAsNew(t *testing.T) {
	PresentStandard(t)
	url := newPgURL(t)
	migrateToSeed(t, url)
	Must(t, MigratePG(context.Background(), url))
	if got := dumpURL(t, url); got != presentStandard {
		t.Fatalf("got:\n%s", got)
	}
}

// The update leaves the standard process of a working board as it is, whatever it is.
func TestUpdateKeepsStandardOfWorkingBoard(t *testing.T) {
	// all steps run once more, the way a board of an earlier schema meets them
	for name, stmts := range map[string][]string{
		"0.11":              nil,
		"0.11 with issues":  nil,
		"0.11, renamed":     {`UPDATE workflow_statuses SET label = 'Ready' WHERE workflow_id = 1 AND key = 'done'`},
		"0.11, one less":    {`DELETE FROM workflow_statuses WHERE workflow_id = 1 AND key = 'qa'`},
		"0.11, no rules":    {`DELETE FROM workflow_transitions WHERE workflow_id = 1`},
		"0.11, other limit": {`UPDATE workflow_statuses SET wip = 9 WHERE workflow_id = 1 AND key = 'review'`},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := openMemSeeded(t, 0)
			Must(t, err)
			PresentStandard(t)
			var id int64
			if strings.HasSuffix(name, "issues") {
				id = Mk(t, s, "x", WithStatus("ready"))
			}
			for _, q := range stmts {
				MustExec(t, s.DB, q)
			}
			before := stdDump(t, s.DB)
			Must(t, MigratePG(context.Background(), PgURL(t, s)))
			applyStandardStep(t, s)
			if got := stdDump(t, s.DB); got != before || !strings.Contains(got, "st ready|To Do") {
				t.Fatalf("changed:\n%s\nwas:\n%s", got, before)
			}
			if id != 0 {
				if got, err := s.Get(context.Background(), id); err != nil || got.Status != "ready" {
					t.Fatalf("the issue: %+v, %v", got, err)
				}
			}
		})
	}
}

func stdFingerprint(s stdStatus) string {
	wo, q := 0, 0
	if s.WaitsOwner {
		wo = 1
	}
	if s.Queue {
		q = 1
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d|%d|%d|%d", s.Key, s.Label, s.Color, s.Category, s.WIP, s.Pos, wo, q)
}

func verifyStandardWorkflow(tx pgxRunner) error {
	w, err := loadStandardWorkflow()
	if err != nil {
		return err
	}
	got, err := tx.column(`SELECT key || '|' || label || '|' || color || '|' || category || '|' || CAST(COALESCE(wip, 0) AS TEXT)
		|| '|' || CAST(pos AS TEXT) || '|' || CAST(CAST(waits_owner AS INTEGER) AS TEXT) || '|' || CAST(CAST(queue AS INTEGER) AS TEXT)
		FROM workflow_statuses WHERE workflow_id = 1`)
	if err != nil {
		return err
	}
	var want []string
	for _, s := range w.Statuses {
		want = append(want, stdFingerprint(s))
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		return fmt.Errorf("statuses:\n got %q\nwant %q", got, want)
	}
	gt, err := tx.column(`SELECT from_key || '>' || to_key FROM workflow_transitions WHERE workflow_id = 1`)
	if err != nil {
		return err
	}
	var wt []string
	for from, tos := range w.Transitions {
		for _, to := range tos {
			wt = append(wt, from+">"+to)
		}
	}
	sort.Strings(gt)
	sort.Strings(wt)
	if strings.Join(gt, "\n") != strings.Join(wt, "\n") {
		return fmt.Errorf("transitions: got %d, want %d", len(gt), len(wt))
	}
	return nil
}
