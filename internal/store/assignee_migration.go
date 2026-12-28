package store

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The triggers keep assignee_id next to the text for every writer of tasks.assignee. Only a change of the text links:
// a user created later never inherits the issues that already carried their name.
const assigneeLinkSQLite = `
	ALTER TABLE tasks ADD COLUMN assignee_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
	CREATE INDEX tasks_assignee_id ON tasks(assignee_id);
	UPDATE tasks SET assignee_id = (SELECT id FROM users WHERE author = tasks.assignee) WHERE assignee <> '';
	CREATE TRIGGER assignee_link_ins AFTER INSERT ON tasks WHEN NEW.assignee <> '' BEGIN
		UPDATE tasks SET assignee_id = (SELECT id FROM users WHERE author = NEW.assignee) WHERE id = NEW.id;
	END;
	CREATE TRIGGER assignee_link_upd AFTER UPDATE OF assignee ON tasks WHEN NEW.assignee IS NOT OLD.assignee BEGIN
		UPDATE tasks SET assignee_id = (SELECT id FROM users WHERE author = NEW.assignee) WHERE id = NEW.id;
	END;`

const unlinkedAssigneesSQL = `SELECT assignee, COUNT(*) FROM tasks WHERE assignee <> '' AND assignee_id IS NULL
	GROUP BY assignee ORDER BY assignee`

func reportUnlinkedAssignees(r migRunner, stamp string) error {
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

func migrateAssigneeLinkSQLite(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'assignee_id'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, assigneeLinkSQLite); err != nil {
		return err
	}
	return reportUnlinkedAssignees(sqlRunner{ctx, tx}, time.Now().UTC().Format(TimeLayout))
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
