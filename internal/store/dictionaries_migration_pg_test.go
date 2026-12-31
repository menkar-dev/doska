package store

import (
	"context"
	"database/sql"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

const dictionariesStep = "schema_pg_037_dictionaries.sql"

func pgSchemaSnapshot(t *testing.T, db *sql.DB) []string {
	t.Helper()
	return pgQueryStrings(t, db, `SELECT 'column ' || table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' || coalesce(column_default, '') || ' ' || coalesce(generation_expression, '')
			FROM information_schema.columns WHERE table_schema = 'public'
		UNION ALL SELECT 'constraint ' || conrelid::regclass::text || ' ' || conname || ' ' || pg_get_constraintdef(oid)
			FROM pg_constraint WHERE connamespace = 'public'::regnamespace
		UNION ALL SELECT 'index ' || indexdef FROM pg_indexes WHERE schemaname = 'public'
		UNION ALL SELECT 'trigger ' || pg_get_triggerdef(oid) FROM pg_trigger WHERE NOT tgisinternal
		UNION ALL SELECT 'grant ' || table_name || ' ' || privilege_type FROM information_schema.role_table_grants WHERE grantee = 'taskboard_app'`)
}

func pgCounts(t *testing.T, db *sql.DB) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, tb := range pgQueryStrings(t, db, `SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'schema_version'`) {
		out[tb] = pgCount(t, db, tb)
	}
	return out
}

// pgBoard is a new database migrated by the given steps.
func pgBoard(t *testing.T, steps []string) (string, *sql.DB) {
	t.Helper()
	db := pgFreshDB(t)
	var name string
	Must(t, db.QueryRow(`SELECT current_database()`).Scan(&name))
	url := PgDBURL(os.Getenv("PG_TEST_URL"), name)
	// the advisory lock of the template keeps role creation of parallel packages apart
	_, admin, err := PgTemplate(os.Getenv("PG_TEST_URL"))
	Must(t, err)
	ctx := context.Background()
	lock, err := admin.Conn(ctx)
	Must(t, err)
	defer lock.Close()
	_, err = lock.ExecContext(ctx, `SELECT pg_advisory_lock(727503)`)
	Must(t, err)
	defer lock.ExecContext(ctx, `SELECT pg_advisory_unlock(727503)`)
	all := PgMigrations
	PgMigrations = steps
	err = MigratePG(ctx, url)
	PgMigrations = all
	Must(t, err)
	return url, db
}

func pgBeforeDictionaries(t *testing.T) (string, *sql.DB) {
	t.Helper()
	url, db := pgBoard(t, PgMigrations[:slices.Index(PgMigrations, dictionariesStep)])
	for _, q := range []string{
		pgSetupProjects,
		`INSERT INTO tasks(id, title, project, status_id, type, priority, points, value, rank, created_at, updated_at)
			SELECT n, 't', 'p', (SELECT min(id) FROM workflow_statuses), (ARRAY['task','bug','story','epic','subtask'])[n], n % 4, 13, 5,
				'a' || n, now(), now() FROM generate_series(1, 5) n`,
		`INSERT INTO task_links(kind, src, dst, created_at) VALUES
			('blocks', 1, 2, now()), ('parent', 4, 1, now()), ('relates_to', 1, 3, now()), ('duplicates', 3, 2, now())`,
	} {
		_, err := db.Exec(q)
		Must(t, err)
	}
	return url, db
}

func TestPgMigrationDictionaries(t *testing.T) {
	ctx := context.Background()
	url, db := pgBeforeDictionaries(t)
	before := pgCounts(t, db)
	const rowsSQL = `SELECT 'task ' || (to_jsonb(t))::text FROM tasks t UNION ALL SELECT 'link ' || (to_jsonb(l) - 'link_type')::text FROM task_links l`
	oldRows := pgQueryStrings(t, db, rowsSQL)

	Must(t, MigratePG(ctx, url))
	after := pgCounts(t, db)
	for tb, n := range before {
		if after[tb] != n {
			t.Errorf("%s: %d rows, was %d", tb, after[tb], n)
		}
	}
	if rows := pgQueryStrings(t, db, rowsSQL); len(rows) != 9 || !slices.Equal(rows, oldRows) {
		t.Errorf("rows changed:\n%v\nwas\n%v", rows, oldRows)
	}
	var n int
	Must(t, db.QueryRow(`SELECT count(*) FROM task_links l JOIN link_types d ON d.key = l.link_type`).Scan(&n))
	if n != 3 {
		t.Errorf("links resolved to the dictionary: %d", n)
	}
	schema := pgSchemaSnapshot(t, db)

	_, fresh := pgBoard(t, PgMigrations)
	if clean := pgSchemaSnapshot(t, fresh); !slices.Equal(clean, schema) {
		t.Errorf("fresh base differs from the migrated one:\n%v\n%v", clean, schema)
	}

	pgApplyFile(t, db, dictionariesStep)
	if again := pgSchemaSnapshot(t, db); !slices.Equal(again, schema) {
		t.Errorf("a second run changed the schema:\n%v", again)
	}
	if !maps.Equal(pgCounts(t, db), after) {
		t.Errorf("a second run changed the rows: %v", pgCounts(t, db))
	}
}

func TestPgMigrationDictionariesNamesBadRows(t *testing.T) {
	ctx := context.Background()
	url, db := pgBeforeDictionaries(t)
	refused := func(want ...string) {
		t.Helper()
		err := MigratePG(ctx, url)
		if err == nil {
			t.Fatal("migrated")
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("no %q in %v", w, err)
			}
		}
		if n := pgCount(t, db, `pg_tables WHERE tablename = 'issue_types'`); n != 0 {
			t.Error("a failed migration left the dictionaries")
		}
	}
	MustExec(t, db, `UPDATE tasks SET type = 'Bug' WHERE id = 2`)
	MustExec(t, db, `UPDATE tasks SET priority = 7 WHERE id = 3`)
	refused("issue id 2 has type 'Bug'", "issue id 3 has type 'story' and priority 7", "this step changed nothing", "task, bug, story, epic, subtask", "0, 1, 2, 3")
	MustExec(t, db, `UPDATE tasks SET type = 'bug' WHERE id = 2`)
	MustExec(t, db, `UPDATE tasks SET priority = 2 WHERE id = 3`)

	MustExec(t, db, `ALTER TABLE task_links DROP CONSTRAINT task_links_kind_check`)
	MustExec(t, db, `INSERT INTO task_links(kind, src, dst, created_at) VALUES ('clones', 1, 5, now())`)
	refused("has kind 'clones'", "parent or one of blocks, duplicates, relates_to")
	MustExec(t, db, `DELETE FROM task_links WHERE kind = 'clones'`)

	MustExec(t, db, `ALTER TABLE task_links ADD CONSTRAINT by_hand CHECK (kind IN ('blocks', 'parent', 'relates_to', 'duplicates'))`)
	refused("by_hand")
	MustExec(t, db, `ALTER TABLE task_links DROP CONSTRAINT by_hand`)
	Must(t, MigratePG(ctx, url))
}
