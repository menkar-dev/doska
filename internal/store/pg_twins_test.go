package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// rerunFrom takes the board back to before step and applies the chain again, as an upgrade from that schema does.
func rerunFrom(t *testing.T, s *Store, step string) {
	t.Helper()
	at := slices.Index(PgMigrations, step)
	if at < 0 {
		t.Fatalf("no migration %s", step)
	}
	MustExec(t, s.DB, `DELETE FROM schema_version WHERE version > ?`, at)
	Must(t, MigratePG(context.Background(), PgURL(t, s)))
}

func TestPgMigrationJournalStatusIDs(t *testing.T) {
	s, err := OpenMem(t, 0)
	Must(t, err)
	ctx := context.Background()
	_, err = s.CreateProject(ctx, ProjectInput{Key: "p", Author: "test"})
	Must(t, err)
	task := Mk(t, s, "a", func(n *NewTask) { n.Project = "p" })
	ins := func(q string, args ...any) int64 {
		id, err := InsertID(ctx, s.DB, q, args...)
		Must(t, err)
		return id
	}
	entry := func(key, args string) int64 {
		return ins(`INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES (?, 'event', 'a', 'запас', now(), ?, ?)`, task, key, args)
	}
	chg := `[{"$":"f","v":"State"},{"$":"s","wf":1,"k":"todo","l":"To Do"},{"$":"s","wf":1,"k":"in_progress","l":"In Progress"},{"$":"p","a":[]}]`
	remap := `[{"$":"s","wf":0,"k":"todo","l":"Backlog"},{"$":"s","wf":1,"k":"done","l":"Done"},{"$":"k","k":"why.x"}]`
	stale := `[{"$":"s","wf":0,"k":"todo","l":"To Do"},{"$":"s","wf":1,"k":"done","l":"Done"},{"$":"k","k":"why.x"}]` // same label as now: the render cannot be kept
	ghost := `[{"$":"f","v":"State"},{"$":"s","wf":1,"k":"ghost","l":"Призрак"},{"$":"s","wf":1,"k":"done","l":"Done"},{"$":"p","a":[]}]`
	eChg, eRemap, eGhost, eStale := entry("ev.chg", chg), entry("ev.status_remap", remap), entry("ev.chg", ghost), entry("ev.status_remap", stale)
	audit := ins(`INSERT INTO audit(at, author, subject, text, key, args) VALUES (now(), 'a', 'workflow:1', 'запас', 'au.wf_saved', ?)`,
		`[{"$":"m","k":"au.wf_changed","a":["n",{"$":"m","k":"au.wf_status_renamed","a":["todo","a","b"]}]},""]`)
	var before [4][]string
	views := []struct{ table, lang string }{{"entries", "ru"}, {"entries", "en"}, {"audit", "ru"}, {"audit", "en"}}
	for i, c := range views {
		before[i] = journalTexts(t, s.DB, c.table, c.lang)
	}

	rerunFrom(t, s, pgGoStep+"journal-status-ids")

	for i, c := range views {
		if after := journalTexts(t, s.DB, c.table, c.lang); strings.Join(after, "\x00") != strings.Join(before[i], "\x00") {
			t.Errorf("render of %s/%s changed:\n%q\n%q", c.table, c.lang, before[i], after)
		}
	}
	var todo int64
	Must(t, s.DB.QueryRow(`SELECT id FROM workflow_statuses WHERE workflow_id = 1 AND key = 'todo'`).Scan(&todo))
	var got []any
	arg := func(id int64, i int) map[string]any {
		Must(t, json.Unmarshal([]byte(journalArgs(t, s.DB, "entries", id)), &got))
		return got[i].(map[string]any)
	}
	if st := arg(eChg, 1); st["id"] == nil || int64(st["id"].(float64)) != todo || st["k"] != "todo" {
		t.Errorf("status not converted: %v", st)
	}
	if st := arg(eRemap, 0); st["id"] == nil || int64(st["id"].(float64)) != todo || int64(st["wf"].(float64)) != 1 {
		t.Errorf("status without a workflow not found by the project of the issue: %v", st)
	}
	if st := arg(eStale, 0); st["id"] != nil || st["u"] == nil || st["l"] != "To Do" {
		t.Errorf("a status with the current label and no workflow was converted: %v", st)
	}
	if st := arg(eGhost, 1); st["id"] != nil || st["u"] == nil || st["k"] != "ghost" || st["l"] != "Призрак" {
		t.Errorf("status that does not exist: %v", st)
	}
	if a := journalArgs(t, s.DB, "audit", audit); !strings.Contains(a, `"sk"`) || !strings.Contains(a, `"id":`) {
		t.Errorf("audit: %s", a)
	}

	MustExec(t, s.DB, `UPDATE workflow_statuses SET key = 'planned', label = 'Запланировано' WHERE id = ?`, todo)
	r := newRenderer(i18n.WithLang(ctx, "ru"), s.DB)
	if txt := r.text("ev.chg", journalArgs(t, s.DB, "entries", eChg), "запас"); !strings.Contains(txt, "Запланировано") {
		t.Errorf("the record does not show the new label: %q", txt)
	}
	if txt := r.text("ev.chg", journalArgs(t, s.DB, "entries", eGhost), "запас"); !strings.Contains(txt, "Призрак") {
		t.Errorf("an unconverted record lost its text: %q", txt)
	}
	if txt := r.text("au.wf_saved", journalArgs(t, s.DB, "audit", audit), "запас"); !strings.Contains(txt, "planned") {
		t.Errorf("the audit does not show the new key: %q", txt)
	}
}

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

func TestPgBranchCatchUp(t *testing.T) {
	s, err := OpenMem(t, 0)
	Must(t, err)
	MustExec(t, s.DB, `ALTER TABLE tasks DROP COLUMN next_sprint`)
	MustExec(t, s.DB, `DROP TABLE task_imports`)
	rerunFrom(t, s, pgGoStep+"branch-catch-up")
	var n int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_name = 'tasks' AND column_name = 'next_sprint' OR table_name = 'task_imports' AND column_name = 'id'`).Scan(&n))
	if n < 1 || pgCount(t, s.DB, "task_imports") != 0 {
		t.Fatalf("the skipped steps were not applied: %d", n)
	}
}

func pgBeforeStatusIDs(t *testing.T) func(string, ...any) []string {
	t.Helper()
	db := pgFreshDB(t)
	pgApplySchema(t, db)
	pgApplyFile(t, db, "schema_pg_002_triggers.sql")
	pgApplyFile(t, db, "schema_pg_003_search.sql")
	pgApplyStandardStep(t, db)
	for _, f := range []string{"schema_pg_005_fields.sql", "schema_pg_006_users.sql", "schema_pg_007_events.sql"} {
		pgApplyFile(t, db, f)
	}
	for _, q := range []string{
		`INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'p', 1, now())`,
		`INSERT INTO tasks(title, project, status, rank, created_at, updated_at) VALUES ('a', 'p', 'done', 'a', now(), now())`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return func(q string, args ...any) []string {
		if strings.HasSuffix(q, ".sql") {
			src, err := pgSchemaFS.ReadFile(q)
			Must(t, err)
			if _, err := db.Exec(string(src)); err != nil {
				return []string{err.Error()}
			}
			return nil
		}
		if strings.HasPrefix(q, "SELECT") {
			return pgQueryStrings(t, db, q, args...)
		}
		_, err := db.Exec(q, args...)
		Must(t, err)
		return nil
	}
}

func TestPgMigrationStatusIDs(t *testing.T) {
	db := pgBeforeStatusIDs(t)
	for _, f := range []string{"schema_pg_008_status_ids.sql", "schema_pg_009_drop_status.sql"} {
		if out := db(f); out != nil {
			t.Fatal(out)
		}
	}
	if got := db(`SELECT ws.key FROM tasks t JOIN workflow_statuses ws ON ws.id = t.status_id`); !slices.Equal(got, []string{"done"}) {
		t.Fatalf("status by number: %v", got)
	}
	if got := db(`SELECT column_name::text FROM information_schema.columns WHERE table_name = 'tasks' AND column_name = 'status'`); len(got) != 0 {
		t.Fatalf("the text column stayed: %v", got)
	}
}

func TestPgMigrationStatusIDsRefusesForeignStatus(t *testing.T) {
	db := pgBeforeStatusIDs(t)
	db(`UPDATE tasks SET status = 'ghost'`)
	if out := db("schema_pg_008_status_ids.sql"); len(out) != 1 || !strings.Contains(out[0], "нет в процессе проекта") {
		t.Fatalf("expected a refusal: %v", out)
	}
	if got := db(`SELECT column_name::text FROM information_schema.columns WHERE table_name = 'tasks' AND column_name = 'status_id'`); len(got) != 0 {
		t.Fatalf("a refused migration left its column: %v", got)
	}
	if got := db(`SELECT status FROM tasks`); !slices.Equal(got, []string{"ghost"}) {
		t.Fatalf("the issue changed: %v", got)
	}
}
