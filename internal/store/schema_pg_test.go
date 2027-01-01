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

func pgCount(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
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
	pgApplyFile(t, db, "schema_pg.sql")

	cases := []struct {
		name  string
		stmts []string
		code  string
	}{
		{"нет такого проекта", []string{`INSERT INTO tasks(title,project,rank,created_at,updated_at) VALUES ('t','нет','a1',now(),now())`}, "23503"},
		{"в проекте есть задачи", []string{pgSetupProjects, pgSetupTask, `DELETE FROM projects WHERE key='p'`}, "23503"},
		{"версия из другого проекта", []string{pgSetupProjects, pgSetupVersionQ, `INSERT INTO tasks(title,project,rank,fix_version,created_at,updated_at) VALUES ('t','p','a1',10,now(),now())`}, "23503"},
		{"версия своего проекта", []string{pgSetupProjects, pgSetupVersionP, `INSERT INTO tasks(title,project,rank,fix_version,created_at,updated_at) VALUES ('t','p','a1',11,now(),now())`}, ""},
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
