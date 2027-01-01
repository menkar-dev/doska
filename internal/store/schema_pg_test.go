package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

func pgFreshDB(t *testing.T) *sql.DB {
	t.Helper()
	raw := PgAdminURL(t)
	admin, err := sql.Open("pgx", raw)
	if err != nil {
		t.Fatal(err)
	}
	var b [6]byte
	rand.Read(b[:])
	name := "tb_test_" + hex.EncodeToString(b[:])
	if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
		admin.Close()
		t.Fatalf("CREATE DATABASE: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("PG_TEST_URL не разбирается") // the error itself would print the URL with the password
	}
	u.Path = "/" + name
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`)
		admin.Close()
	})
	return db
}

func pgApplySchema(t *testing.T, db *sql.DB) {
	t.Helper()
	src, err := os.ReadFile("schema_pg.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(src)); err != nil {
		t.Fatalf("schema_pg.sql: %v", err)
	}
}

func pgApplyFile(t *testing.T, db *sql.DB, name string) {
	t.Helper()
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(src)); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func pgQueryStrings(t *testing.T, db *sql.DB, q string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func pgCatalog(t *testing.T, db *sql.DB) string {
	t.Helper()
	var parts []string
	parts = append(parts, pgQueryStrings(t, db, `SELECT table_name||'.'||column_name||':'||data_type||':'||is_nullable||':'||is_identity
		FROM information_schema.columns WHERE table_schema='public'`)...)
	parts = append(parts, pgQueryStrings(t, db, `SELECT indexdef FROM pg_indexes WHERE schemaname='public'`)...)
	parts = append(parts, pgQueryStrings(t, db, `SELECT conrelid::regclass||':'||conname||':'||pg_get_constraintdef(oid)
		FROM pg_constraint WHERE connamespace='public'::regnamespace`)...)
	parts = append(parts, pgQueryStrings(t, db, `SELECT viewname||':'||definition FROM pg_views WHERE schemaname='public'`)...)
	return strings.Join(parts, "\n")
}

func pgCount(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestPgSchemaIdempotent(t *testing.T) {
	db := pgFreshDB(t)
	pgApplySchema(t, db)
	first := pgCatalog(t, db)
	wf, st := pgCount(t, db, "workflows"), pgCount(t, db, "workflow_statuses")
	if _, err := db.Exec(`INSERT INTO labels(key,name,created_at) VALUES ('keep','keep',now())`); err != nil {
		t.Fatal(err)
	}
	pgApplySchema(t, db)
	if second := pgCatalog(t, db); second != first {
		t.Error("каталог после второго прогона отличается от первого")
	}
	if pgCount(t, db, "workflows") != wf || pgCount(t, db, "workflow_statuses") != st || pgCount(t, db, "flow_rev") != 1 {
		t.Error("повторный прогон размножил начальные данные")
	}
	if pgCount(t, db, "labels") != 1 {
		t.Error("повторный прогон тронул данные")
	}
	var id int
	if err := db.QueryRow(`INSERT INTO workflows(name,created_at,updated_at) VALUES ('Второй',now(),now()) RETURNING id`).Scan(&id); err != nil || id != 2 {
		t.Errorf("следующий id процесса = %d, %v; ждали 2", id, err)
	}
	// A live database: workflow 1 replaced by another.
	for _, q := range []string{
		`INSERT INTO workflows(id,name,is_default,created_at,updated_at) VALUES (5,'Основной',false,now(),now())`,
		`INSERT INTO workflow_statuses(workflow_id,key,label,category,pos) VALUES (5,'ready','Ready','active',0)`,
		`UPDATE workflows SET is_default=false WHERE id=1`,
		`UPDATE workflows SET is_default=true WHERE id=5`,
		`DELETE FROM workflows WHERE id=1`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var seqBefore int
	if err := db.QueryRow(`SELECT nextval(pg_get_serial_sequence('workflows','id'))`).Scan(&seqBefore); err != nil {
		t.Fatal(err)
	}
	pgApplySchema(t, db)
	if n := pgCount(t, db, "workflows WHERE id = 1"); n != 0 {
		t.Error("повторный прогон воскресил процесс №1")
	}
	if n := pgCount(t, db, "workflow_statuses WHERE workflow_id = 5"); n != 1 {
		t.Errorf("статусов процесса №5: %d, ждали 1 (сид не должен трогать живую базу)", n)
	}
	if n := pgCount(t, db, "workflow_statuses WHERE workflow_id = 1"); n != 0 {
		t.Error("повторный прогон воскресил статусы процесса №1")
	}
	var seqAfter int
	if err := db.QueryRow(`SELECT nextval(pg_get_serial_sequence('workflows','id'))`).Scan(&seqAfter); err != nil || seqAfter <= seqBefore {
		t.Errorf("последовательность workflows: было %d, стало %d (%v) — двигать назад нельзя", seqBefore, seqAfter, err)
	}
}

func pgApplyStandardStep(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	err = conn.Raw(func(dc any) error {
		tx, err := dc.(*stdlib.Conn).Conn().Begin(ctx)
		if err != nil {
			return err
		}
		for _, step := range []func() error{
			func() error { _, err := tx.Exec(ctx, `CREATE TABLE fresh_init(x INTEGER)`); return err },
			func() error { return standardWorkflowPG(ctx, tx) },
			func() error { _, err := tx.Exec(ctx, `DROP TABLE fresh_init`); return err },
		} {
			if err := step(); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}
		return tx.Commit(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func pgTry(t *testing.T, db *sql.DB, stmts ...string) error {
	t.Helper()
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i, s := range stmts {
		if _, err := tx.Exec(s); err != nil {
			if i < len(stmts)-1 {
				t.Fatalf("подготовка %q: %v", s, err)
			}
			return err
		}
	}
	return nil
}

const (
	pgSetupProjects = `INSERT INTO projects(key,name,workflow_id,created_at) VALUES ('p','P',1,now()),('q','Q',1,now())`
	pgSetupVersionQ = `INSERT INTO versions(id,project,name,created_at) VALUES (10,'q','v1',now())`
	pgSetupVersionP = `INSERT INTO versions(id,project,name,created_at) VALUES (11,'p','v1',now())`
	pgSetupTask     = `INSERT INTO tasks(id,title,project,rank,created_at,updated_at) VALUES (1,'t','p','a1',now(),now())`
	pgSetupTask2    = `INSERT INTO tasks(id,title,project,rank,created_at,updated_at) VALUES (2,'u','p','a2',now(),now())`
)

func TestPgSchemaBehavior(t *testing.T) {
	db := pgFreshDB(t)
	pgApplySchema(t, db)

	cases := []struct {
		name  string
		stmts []string
		code  string
	}{
		{"снят CHECK приоритета", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,priority,created_at,updated_at) VALUES ('t','p','a1',9,now(),now())`}, ""},
		{"снят CHECK типа", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,type,created_at,updated_at) VALUES ('t','p','a1','вообще-другой',now(),now())`}, ""},
		{"снят CHECK шкалы SP", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,points,created_at,updated_at) VALUES ('t','p','a1',4,now(),now())`}, ""},
		{"снят CHECK ценности", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,value,created_at,updated_at) VALUES ('t','p','a1',99,now(),now())`}, ""},
		{"нет такого проекта", []string{`INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','нет','a1',now(),now())`}, "23503"},
		{"задача без проекта", []string{`INSERT INTO tasks(title,rank,created_at,updated_at) VALUES ('t','a1',now(),now())`}, ""},
		{"в проекте есть задачи", []string{pgSetupProjects, pgSetupTask, `DELETE FROM projects WHERE key='p'`}, "23503"},
		{"версия из другого проекта", []string{pgSetupProjects, pgSetupVersionQ, `INSERT INTO tasks(title,project,rank,fix_version,created_at,updated_at) VALUES ('t','p','a1',10,now(),now())`}, "23503"},
		{"версия своего проекта", []string{pgSetupProjects, pgSetupVersionP, `INSERT INTO tasks(title,project,rank,fix_version,created_at,updated_at) VALUES ('t','p','a1',11,now(),now())`}, ""},
		{"версия у задачи без проекта", []string{pgSetupProjects, pgSetupVersionP, `INSERT INTO tasks(title,rank,fix_version,created_at,updated_at) VALUES ('t','a1',11,now(),now())`}, "23514"},
		{"смена проекта при чужой версии", []string{pgSetupProjects, pgSetupVersionP, `INSERT INTO tasks(id,title,project,rank,fix_version,created_at,updated_at) VALUES (1,'t','p','a1',11,now(),now())`, `UPDATE tasks SET project='q' WHERE id=1`}, "23503"},
		{"начало позже срока", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,start_date,due,created_at,updated_at) VALUES ('t','p','a1','2026-12-05','2026-12-04',now(),now())`}, "23514"},
		{"ранг на нуль", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','p','a10',now(),now())`}, "23514"},
		{"ранг с заглавной", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','p','A1',now(),now())`}, "23514"},
		{"ранг уникален", []string{pgSetupProjects, pgSetupTask, `INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','p','a1',now(),now())`}, "23505"},
		{"seq уникален в проекте", []string{pgSetupProjects, `INSERT INTO tasks(title,project,rank,seq,created_at,updated_at) VALUES ('t','p','a1',1,now(),now())`, `INSERT INTO tasks(title,project,rank,seq,created_at,updated_at) VALUES ('t','p','a2',1,now(),now())`}, "23505"},
		{"пустой заголовок", []string{`INSERT INTO tasks(title,rank,created_at,updated_at) VALUES ('  ','a1',now(),now())`}, "23514"},
		{"цвет метки", []string{`INSERT INTO labels(key,name,color,created_at) VALUES ('k','k','red',now())`}, "23514"},
		{"префикс проекта", []string{`INSERT INTO projects(key,name,workflow_id,prefix,created_at) VALUES ('p','P',1,'a1',now())`}, "23514"},
		{"категория статуса", []string{`INSERT INTO workflow_statuses(workflow_id,key,label,category,pos) VALUES (1,'x','X','прочее',9)`}, "23514"},
		{"второй процесс по умолчанию", []string{`INSERT INTO workflows(name,is_default,created_at,updated_at) VALUES ('Z',true,now(),now())`}, "23505"},
		{"второй активный спринт", []string{`INSERT INTO sprints(name,state,created_at) VALUES ('a','active',now())`, `INSERT INTO sprints(name,state,created_at) VALUES ('b','active',now())`}, "23505"},
		{"минуты работы", []string{pgSetupProjects, pgSetupTask, `INSERT INTO worklogs(task_id,author,minutes,day,created_at) VALUES (1,'a',0,'2026-12-04',now())`}, "23514"},
		{"связь с собой", []string{pgSetupProjects, pgSetupTask, `INSERT INTO task_links(kind,src,dst,created_at) VALUES ('blocks',1,1,now())`}, "23514"},
		{"relates_to по возрастанию", []string{pgSetupProjects, pgSetupTask, pgSetupTask2, `INSERT INTO task_links(kind,src,dst,created_at) VALUES ('relates_to',2,1,now())`}, "23514"},
		{"один родитель", []string{pgSetupProjects, pgSetupTask, pgSetupTask2,
			`INSERT INTO tasks(id,title,project,rank,created_at,updated_at) VALUES (3,'v','p','a3',now(),now())`,
			`INSERT INTO task_links(kind,src,dst,created_at) VALUES ('parent',1,2,now())`,
			`INSERT INTO task_links(kind,src,dst,created_at) VALUES ('parent',3,2,now())`}, "23505"},
		{"каскад: комментарий уходит с задачей", []string{pgSetupProjects, pgSetupTask,
			`INSERT INTO entries(task_id,kind,author,text,at) VALUES (1,'comment','a','x',now())`, `DELETE FROM tasks WHERE id=1`}, ""},
		{"custom по умолчанию — пустой объект", []string{pgSetupProjects, pgSetupTask,
			`DO $$ BEGIN IF (SELECT custom FROM tasks WHERE id=1) <> '{}'::jsonb THEN RAISE EXCEPTION 'custom'; END IF; END $$`}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := pgTry(t, db, c.stmts...)
			var pe *pgconn.PgError
			switch {
			case c.code == "" && err != nil:
				t.Errorf("ждали успех, получили %v", err)
			case c.code != "" && !errors.As(err, &pe):
				t.Errorf("ждали SQLSTATE %s, получили %v", c.code, err)
			case c.code != "" && pe.Code != c.code:
				t.Errorf("ждали SQLSTATE %s, получили %s: %v", c.code, pe.Code, err)
			}
		})
	}

	t.Run("удаление версии обнуляет только fix_version", func(t *testing.T) {
		tx, _ := db.Begin()
		defer tx.Rollback()
		for _, s := range []string{pgSetupProjects, pgSetupVersionP,
			`INSERT INTO tasks(id,title,project,rank,fix_version,created_at,updated_at) VALUES (1,'t','p','a1',11,now(),now())`,
			`DELETE FROM versions WHERE id=11`} {
			if _, err := tx.Exec(s); err != nil {
				t.Fatal(err)
			}
		}
		var fv sql.NullInt64
		var pr sql.NullString
		if err := tx.QueryRow(`SELECT fix_version, project FROM tasks WHERE id=1`).Scan(&fv, &pr); err != nil {
			t.Fatal(err)
		}
		if fv.Valid || pr.String != "p" {
			t.Errorf("fix_version=%v project=%v: ждали NULL и 'p'", fv, pr)
		}
	})

	t.Run("GIN обслуживает custom @>", func(t *testing.T) {
		tx, _ := db.Begin()
		defer tx.Rollback()
		tx.Exec(`SET LOCAL enable_seqscan = off`)
		rows, err := tx.Query(`EXPLAIN SELECT id FROM tasks WHERE custom @> '{"cf_env":"prod"}'`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan strings.Builder
		for rows.Next() {
			var l string
			rows.Scan(&l)
			plan.WriteString(l + "\n")
		}
		if !strings.Contains(plan.String(), "tasks_custom") {
			t.Errorf("план не использует tasks_custom:\n%s", plan.String())
		}
	})

	t.Run("роль приложения: только DML", func(t *testing.T) {
		tx, _ := db.Begin()
		defer tx.Rollback()
		if _, err := tx.Exec(`SET LOCAL ROLE taskboard_app`); err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{
			`INSERT INTO sprints(name,created_at) VALUES ('s',now())`,
			`UPDATE sprints SET goal='g'`,
			`SELECT count(*) FROM task_state`,
			`DELETE FROM sprints`,
		} {
			if _, err := tx.Exec(s); err != nil {
				t.Errorf("приложению нужно: %s: %v", s, err)
			}
		}
		// Each attempt in a savepoint, since an error aborts the transaction.
		for _, s := range []string{
			`CREATE TABLE zz(i int)`,
			`DROP TABLE tasks`,
			`ALTER TABLE tasks ADD COLUMN zz int`,
			`TRUNCATE tasks`,
			`DROP INDEX tasks_custom`,
			`DROP VIEW task_state`,
		} {
			tx.Exec(`SAVEPOINT s`)
			_, err := tx.Exec(s)
			var pe *pgconn.PgError
			if !errors.As(err, &pe) || pe.Code != "42501" {
				t.Errorf("приложению нельзя: %s: получили %v", s, err)
			}
			tx.Exec(`ROLLBACK TO SAVEPOINT s`)
		}
	})
}

// Aliases of owner do not become agents, and a repeat changes nothing.
func TestPgDirectoryMigration(t *testing.T) {
	db := pgFreshDB(t)
	pgApplySchema(t, db)
	pgApplyStandardStep(t, db)
	for _, f := range []string{"schema_pg_005_fields.sql", "schema_pg_006_users.sql", "schema_pg_007_events.sql",
		"schema_pg_008_status_ids.sql", "schema_pg_009_drop_status.sql"} {
		pgApplyFile(t, db, f)
	}
	for _, q := range []string{
		`INSERT INTO users(username, name, role, created_at) VALUES ('owner', 'Owner', 'admin', now()), ('alice', 'Алиса', 'member', now())`,
		`INSERT INTO saved_filters(name, name_key, jql, author, created_at, updated_at) VALUES
			('a', 'a', 'project = x', 'bot-one', now(), now()), ('b', 'b', 'project = x', 'OWNER', now(), now()),
			('c', 'c', 'project = x', 'владелец', now(), now()), ('e', 'e', 'project = x', 'alice', now(), now())`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ctx := context.Background()
	for range 2 {
		pgApplyFile(t, db, "schema_pg_010_directory.sql")
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = conn.Raw(func(dc any) error {
			tx, err := dc.(*stdlib.Conn).Conn().Begin(ctx)
			if err != nil {
				return err
			}
			if err := seedAgentsPG(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
			return tx.Commit(ctx)
		})
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	got := pgQueryStrings(t, db, `SELECT author || ':' || kind || ':' || username FROM users ORDER BY author`)
	want := []string{"alice:human:alice", "bot-one:agent:" + AgentUsername("bot-one"), "владелец:owner:owner"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("справочник: %v, ждали %v", got, want)
	}
}

// A repeated run does not bring back removed members.
func TestPgRolesMigration(t *testing.T) {
	db := pgFreshDB(t)
	pgApplySchema(t, db)
	pgApplyStandardStep(t, db)
	for _, f := range []string{"schema_pg_005_fields.sql", "schema_pg_006_users.sql", "schema_pg_007_events.sql",
		"schema_pg_008_status_ids.sql", "schema_pg_009_drop_status.sql", "schema_pg_010_directory.sql"} {
		pgApplyFile(t, db, f)
	}
	for _, q := range []string{
		`INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('alfa', 'Alfa', 1, now()), ('bravo', 'Bravo', 1, now())`,
		`INSERT INTO users(id, username, name, role, kind, author, created_at) VALUES
			(1, 'owner', 'Owner', 'admin', 'owner', 'владелец', now()), (2, 'eve', 'Eve', 'member', 'human', 'eve', now()),
			(3, '~bot', 'bot-kilo', 'member', 'agent', 'bot-kilo', now())`,
		`INSERT INTO project_members(project, user_id, role) VALUES ('alfa', 2, 'editor'), ('bravo', 2, 'viewer')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ctx := context.Background()
	apply := func() {
		pgApplyFile(t, db, "schema_pg_011_roles.sql")
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		err = conn.Raw(func(dc any) error {
			tx, err := dc.(*stdlib.Conn).Conn().Begin(ctx)
			if err != nil {
				return err
			}
			if err := seedRolesPG(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
			return tx.Commit(ctx)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	apply()
	members := `SELECT project || ':' || subject || ':' || role FROM project_role_members ORDER BY 1`
	got := pgQueryStrings(t, db, members)
	want := []string{"alfa:1:administrator", "alfa:2:developer", "alfa:3:developer", "bravo:1:administrator", "bravo:2:viewer", "bravo:3:developer"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("участники после посева: %v, ждали %v", got, want)
	}
	grants := pgQueryStrings(t, db, `SELECT role || ':' || string_agg(permission, ',' ORDER BY permission) FROM scheme_grants GROUP BY role ORDER BY role`)
	if strings.Join(grants, " ") != "administrator:administer,browse,comment,create,delete,edit,manage_sprints,transition "+
		"developer:browse,comment,create,edit,transition viewer:browse" {
		t.Fatalf("выдача схемы по умолчанию: %v", grants)
	}
	if n := pgQueryStrings(t, db, `SELECT key FROM projects WHERE permission_scheme IS NULL`); len(n) != 0 {
		t.Fatalf("проекты без схемы: %v", n)
	}
	if _, err := db.Exec(`DELETE FROM project_role_members WHERE subject = '2'`); err != nil {
		t.Fatal(err)
	}
	apply()
	if got := pgQueryStrings(t, db, members); len(got) != 4 {
		t.Fatalf("повторный накат вернул участников: %v", got)
	}
}
