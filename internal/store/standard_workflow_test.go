package store

// процесс «Standard» по умолчанию — форма живой доски, посев только в нетронутую базу.

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// stdDump — всё, что описывает процесс №1: статусы со всеми флагами и переходы.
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
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := verifyStandardWorkflow(sqlStdTx{context.Background(), tx}); err != nil {
		t.Fatal(err)
	}
}

// stdReseed возвращает процесс №1 к начальному посеву (шесть статусов без переходов) —
// таким его оставляют SQLite №3+№25 и schema_pg.sql, пока шаг миграции не отработал.
func stdReseed(t testing.TB, s *Store) {
	t.Helper()
	w, err := loadStandardWorkflow()
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DELETE FROM workflow_transitions WHERE workflow_id = 1`, `DELETE FROM workflow_statuses WHERE workflow_id = 1`} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	d := stdDialect{boolean: testBackendPG}
	for _, u := range w.Untouched {
		if _, err := s.DB.Exec(`INSERT INTO workflow_statuses (workflow_id, key, label, color, category, pos, waits_owner, queue)
			VALUES (1, ?, ?, ?, ?, ?, ?, ?)`, u.Key, u.Label, u.Color, u.Category, u.Pos, d.flag(u.WaitsOwner), d.flag(u.Queue)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStandardWorkflowDefinition(t *testing.T) {
	w, err := loadStandardWorkflow()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for from, tos := range w.Transitions {
		n += len(tos)
		for _, to := range append([]string{from}, tos...) {
			ok := false
			for _, s := range w.Statuses {
				ok = ok || s.Key == to
			}
			if !ok {
				t.Errorf("переход %s → … ссылается на неизвестный статус %q", from, to)
			}
		}
	}
	if len(w.Statuses) != 9 || n != 35 {
		t.Fatalf("статусов %d (ждали 9), переходов %d (ждали 35)", len(w.Statuses), n)
	}
}

// Свежая база: «Standard» равен описанию — статусы, подписи, цвета, категории, queue, waits_owner, WIP, 35 переходов;
// процесса «Doska» нет.
func TestStandardWorkflowOnFreshDatabase(t *testing.T) {
	s, err := openMemSeeded(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stdVerify(t, s)
	var nst, ntr, nwf int
	s.DB.QueryRow(`SELECT count(*) FROM workflow_statuses WHERE workflow_id = 1`).Scan(&nst)
	s.DB.QueryRow(`SELECT count(*) FROM workflow_transitions WHERE workflow_id = 1`).Scan(&ntr)
	s.DB.QueryRow(`SELECT count(*) FROM workflows`).Scan(&nwf)
	if nst != 9 || ntr != 35 || nwf != 1 {
		t.Fatalf("статусов %d, переходов %d, процессов %d", nst, ntr, nwf)
	}
	// Правила действуют: из Backlog нельзя сразу в Done.
	ctx := context.Background()
	task, err := s.Create(ctx, NewTask{Title: "x", Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	done := "done"
	if _, err := s.Update(ctx, task.ID, Patch{Status: &done, Author: "test"}); err == nil {
		t.Fatal("переход Backlog → Done прошёл по графу «Standard»")
	}
}

// Нетронутый посев достраивается один раз; повтор ничего не меняет; задачи остаются в своих статусах.
func TestStandardWorkflowUpgradesUntouchedSeedOnce(t *testing.T) {
	s, err := openMemSeeded(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	want := stdDump(t, s.DB)
	stdReseed(t, s)
	keys := []string{"todo", "in_progress", "waiting_owner", "done", "cancelled"}
	var ids []int64
	for _, st := range keys {
		tk, err := s.Create(context.Background(), NewTask{Title: st, Author: "test"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, st, tk.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tk.ID)
	}
	if stdDump(t, s.DB) == want {
		t.Fatal("посев не отличается от цели — тест ничего не проверяет")
	}
	audits := func() (n int) {
		s.DB.QueryRow(`SELECT count(*) FROM audit WHERE subject = 'workflow:1' AND text LIKE '%DOSKA-144%'`).Scan(&n)
		return
	}
	a0 := audits()
	applyStandardStep(t, s)
	if got := stdDump(t, s.DB); got != want {
		t.Fatalf("после шага:\n%s\nждали:\n%s", got, want)
	}
	stdVerify(t, s)
	applyStandardStep(t, s) // идемпотентность
	if got := stdDump(t, s.DB); got != want {
		t.Fatalf("повторный шаг изменил процесс:\n%s", got)
	}
	if n := audits(); n != a0+1 {
		t.Fatalf("записей журнала о шаге %d, ждали %d (одна на шаг, повтор не пишет)", n, a0+1)
	}
	for i, st := range keys {
		var got string
		s.DB.QueryRow(`SELECT status FROM tasks WHERE id = ?`, ids[i]).Scan(&got)
		if got != st {
			t.Errorf("задача %d: статус %q, был %q", ids[i], got, st)
		}
	}
}

// Правленый «Standard» (как на живой доске) шаг не трогает — ни одной строки.
func TestStandardWorkflowLeavesCustomisedAlone(t *testing.T) {
	cases := map[string][]string{
		"переименован статус":  {`UPDATE workflow_statuses SET label = 'Готово' WHERE workflow_id = 1 AND key = 'done'`},
		"лишний переход":       {`INSERT INTO workflow_transitions (workflow_id, from_key, to_key) VALUES (1, 'todo', 'done')`},
		"лишний статус":        {`INSERT INTO workflow_statuses (workflow_id, key, label, color, category, pos) VALUES (1, 'review', 'Review', '#0c8599', 'active', 9)`},
		"снят статус":          {`DELETE FROM workflow_statuses WHERE workflow_id = 1 AND key = 'cancelled'`},
		"WIP":                  {`UPDATE workflow_statuses SET wip = 2 WHERE workflow_id = 1 AND key = 'in_progress'`},
		"цвет":                 {`UPDATE workflow_statuses SET color = '#000000' WHERE workflow_id = 1 AND key = 'todo'`},
		"процесс переименован": {`UPDATE workflows SET name = 'Основной' WHERE id = 1`},
	}
	for name, stmts := range cases {
		t.Run(name, func(t *testing.T) {
			s, err := openMemSeeded(t, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			stdReseed(t, s)
			for _, q := range stmts {
				if _, err := s.DB.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			before := stdDump(t, s.DB)
			var wfName string
			s.DB.QueryRow(`SELECT name FROM workflows WHERE id = 1`).Scan(&wfName)
			var audits int
			s.DB.QueryRow(`SELECT count(*) FROM audit`).Scan(&audits)
			applyStandardStep(t, s)
			if got := stdDump(t, s.DB); got != before {
				t.Fatalf("правленый процесс изменён:\n%s\nбыло:\n%s", got, before)
			}
			var after string
			s.DB.QueryRow(`SELECT name FROM workflows WHERE id = 1`).Scan(&after)
			var audits2 int
			s.DB.QueryRow(`SELECT count(*) FROM audit`).Scan(&audits2)
			if after != wfName || audits2 != audits {
				t.Fatalf("процесс %q → %q, журнал %d → %d", wfName, after, audits, audits2)
			}
		})
	}
}

// Сквозной путь SQLite: база на user_version 25 с нетронутым посевом при открытии получает №26;
// с правкой — остаётся как была; повторное открытие ничего не меняет.
func TestStandardWorkflowMigration26(t *testing.T) {
	SkipPG(t, "user_version и файл — только SQLite")
	for _, edited := range []bool{false, true} {
		path := t.TempDir() + "/m.db"
		s, err := OpenFile(t, path, 0)
		if err != nil {
			t.Fatal(err)
		}
		want := stdDump(t, s.DB)
		stdReseed(t, s)
		if edited {
			if _, err := s.DB.Exec(`UPDATE workflow_statuses SET label = 'Сделано' WHERE workflow_id = 1 AND key = 'done'`); err != nil {
				t.Fatal(err)
			}
			want = stdDump(t, s.DB)
		}
		// Откат до 25 повторяет и №27 — его следы убираем, чтобы он накатился заново.
		if _, err := s.DB.Exec(`DROP TABLE fields; DROP INDEX sessions_user; ALTER TABLE sessions DROP COLUMN user_id; DROP TABLE project_members; DROP TABLE users; ALTER TABLE tasks DROP COLUMN custom`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`PRAGMA user_version = 25`); err != nil {
			t.Fatal(err)
		}
		s.Close()
		for i := 0; i < 2; i++ {
			if s, err = OpenFile(t, path, 0); err != nil {
				t.Fatal(err)
			}
			if got := stdDump(t, s.DB); got != want {
				t.Fatalf("правка=%v, открытие %d:\n%s\nждали:\n%s", edited, i+1, got, want)
			}
			s.Close()
		}
	}
}
