package store

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const unlinkedAssigneesSQL = `SELECT assignee, COUNT(*) FROM tasks WHERE assignee <> '' AND assignee_id IS NULL
	GROUP BY assignee ORDER BY assignee`

func reportUnlinkedAssignees(r pgxRunner, stamp string) error {
	rows, err := r.rows(unlinkedAssigneesSQL)
	if err != nil || len(rows) == 0 {
		return err
	}
	list := make([]string, len(rows))
	for i, x := range rows {
		list[i] = fmt.Sprintf("%q (issues: %d)", migStr(x[0]), migInt(x[1]))
	}
	slices.Sort(list) // the database collations order names differently
	text := fmt.Sprintf("Assignee names with no user, left as text without a link (%d): %s", len(rows), strings.Join(list, "; "))
	log.Printf("assignee migration: %s", text)
	return r.exec(`INSERT INTO audit(at, author, subject, text) VALUES (?, 'migration', 'assignee', ?)`, stamp, text)
}

func migrateAssigneeLinkPG(ctx context.Context, tx pgx.Tx) error {
	r := pgxRunner{ctx, tx}
	have, err := r.rows(`SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
		AND table_name = 'tasks' AND column_name = 'assignee_id'`)
	if err != nil || len(have) > 0 {
		return err
	}
	ddl, err := pgSchemaFS.ReadFile("schema_pg_019_assignee.sql")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, string(ddl)); err != nil {
		return err
	}
	return reportUnlinkedAssignees(r, time.Now().UTC().Format(TimeLayout))
}
