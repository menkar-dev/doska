package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// миграция №24: три «Спринт 1» трёх проектов (идут вместе) сливаются
// в один «Sprint 1»; задачи, burndown и объём переезжают в него; закрытый и
// запланированный спринты переименовываются и остаются; база целостна.
func TestMigration24MergesPerProjectSprints(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v23.db")
	db := MigrateTo(t, path, 23) // база на текущей схеме, как на живой доске
	for _, k := range []string{"a", "b", "c"} {
		MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES (?, ?, 1, 'x', ?, 10)`, k, k, "P"+strings.ToUpper(k))
	}
	MustExec(t, db, `INSERT INTO sprints(id, project, name, goal, state, start_date, end_date, capacity, committed, started_at, created_at) VALUES
		(1, 'a', 'Спринт 1', 'цель A', 'active', '2026-12-04', '2026-12-11', 10, 8, '2026-12-04T05:00:00.000Z', '2026-12-03T05:00:00.000Z'),
		(2, 'b', 'Спринт 1', '', 'active', '2026-12-04', '2026-12-11', NULL, 5, '2026-12-04T05:00:00.000Z', '2026-12-03T06:00:00.000Z'),
		(3, 'c', 'Спринт 1', 'цель C', 'active', '2026-12-04', '2026-12-11', 4, 2, '2026-12-04T05:00:00.000Z', '2026-12-03T07:00:00.000Z')`)
	MustExec(t, db, `INSERT INTO sprints(id, project, name, state, start_date, end_date, started_at, completed_at, created_at, scope_points) VALUES
		(4, 'a', 'Спринт 0', 'closed', '2026-11-20', '2026-11-27', 'x', '2026-11-27T05:00:00.000Z', '2026-11-19T05:00:00.000Z', 3)`)
	MustExec(t, db, `INSERT INTO sprints(id, project, name, state, created_at) VALUES (5, 'b', 'Спринт 2', 'planned', '2026-12-03T05:00:00.000Z')`)
	MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, sprint, points) VALUES
		(1, 'a1', 'in_progress', 'a', 'ia', 'x', 'x', 1, 1, 3),
		(2, 'b1', 'in_progress', 'b', 'ib', 'x', 'x', 1, 2, 5),
		(3, 'c1', 'in_progress', 'c', 'ic', 'x', 'x', 1, 3, 2),
		(4, 'done0', 'done', 'a', 'id', 'x', 'x', 2, 4, 3),
		(5, 'b2', 'in_progress', 'b', 'ie', 'x', 'x', 2, 5, 1)`)
	MustExec(t, db, `INSERT INTO sprint_burndown(sprint_id, day, scope, remaining) VALUES
		(1, '2026-12-04', 3, 3), (2, '2026-12-04', 5, 5), (3, '2026-12-04', 2, 2), (1, '2026-12-05', 3, 1)`)
	MustExec(t, db, `INSERT INTO sprint_tasks(sprint_id, task_id, points, category) VALUES (4, 4, 3, 'done')`)
	db.Close()

	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v23 → v24: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v23-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок перед миграцией: %v", snaps)
	}
	var ic string
	s.DB.QueryRow(`PRAGMA integrity_check`).Scan(&ic)
	var fk int
	rows, _ := s.DB.Query(`PRAGMA foreign_key_check`)
	for rows.Next() {
		fk++
	}
	rows.Close()
	if ic != "ok" || fk != 0 {
		t.Fatalf("целостность: %s, нарушений внешних ключей %d", ic, fk)
	}

	all, err := s.Sprints(ctx, true)
	if err != nil || len(all) != 3 {
		t.Fatalf("спринты после слияния: %v %+v", err, all)
	}
	act, err := s.ActiveSprint(ctx)
	if err != nil || act == nil || act.Name != "Sprint 1" || act.ID != 1 || act.StartDate != "2026-12-04" || act.EndDate != "2026-12-11" {
		t.Fatalf("идущий: %v %+v", err, act)
	}
	if act.Tasks != 3 || act.Points != 10 || act.Capacity == nil || *act.Capacity != 14 || act.Committed == nil || *act.Committed != 15 {
		t.Fatalf("объём слитого: tasks %d, SP %d, capacity %v, committed %v", act.Tasks, act.Points, act.Capacity, act.Committed)
	}
	if act.Goal != "цель A; цель C" {
		t.Fatalf("цель слитого: %q", act.Goal)
	}
	for _, id := range []int64{1, 2, 3} {
		tk, err := s.Get(ctx, id)
		if err != nil || tk.SprintID == nil || *tk.SprintID != 1 || tk.SprintName != "Sprint 1" {
			t.Fatalf("задача #%d не в общем спринте: %v %+v", id, err, tk)
		}
	}
	var scope, rem, n int
	s.DB.QueryRow(`SELECT scope, remaining FROM sprint_burndown WHERE sprint_id = 1 AND day = '2026-12-04'`).Scan(&scope, &rem)
	s.DB.QueryRow(`SELECT COUNT(*) FROM sprint_burndown WHERE day <= '2026-12-05'`).Scan(&n) // открытие базы дописывает точку за сегодня
	if scope != 10 || rem != 10 || n != 2 {
		t.Fatalf("burndown слитого: scope %d, remaining %d, строк %d", scope, rem, n)
	}
	var closed, planned string
	s.DB.QueryRow(`SELECT name FROM sprints WHERE id = 4`).Scan(&closed)
	s.DB.QueryRow(`SELECT name FROM sprints WHERE id = 5`).Scan(&planned)
	if closed != "Sprint 0" || planned != "Sprint 2" {
		t.Fatalf("имена остальных: %q %q", closed, planned)
	}
	if tk, _ := s.Get(ctx, 4); tk.SprintID == nil || *tk.SprintID != 4 {
		t.Fatalf("задача закрытого спринта: %+v", tk)
	}
	// Колонки project больше нет; второй идущий спринт база не примет.
	if _, err := s.DB.Exec(`SELECT project FROM sprints`); err == nil {
		t.Fatal("sprints.project должна исчезнуть")
	}
	if _, err := s.DB.Exec(`UPDATE sprints SET state = 'active' WHERE id = 5`); err == nil {
		t.Fatal("два идущих спринта на доске")
	}
	if _, err := s.DB.Exec(`INSERT INTO sprints(name, created_at) VALUES ('Sprint 1', 'x')`); err == nil {
		t.Fatal("имя спринта должно быть уникально на доске")
	}
	// Идущий спринт по-прежнему можно завершить, а «current» понимает любой проект.
	if id, err := s.SprintRef(ctx, "current"); err != nil || id != 1 {
		t.Fatalf("current: %d %v", id, err)
	}
}

// миграция №24 и не идущие спринты: запланированные с одним именем и датами сливаются,
// закрытые — тоже (замороженный состав и burndown складываются), а то же имя с другими
// датами остаётся отдельным спринтом с проектом в имени.
func TestMigration24MergesPlannedAndClosedSprints(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v23.db")
	db := MigrateTo(t, path, 23)
	for _, k := range []string{"a", "b"} {
		MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES (?, ?, 1, 'x', ?, 10)`, k, k, "P"+strings.ToUpper(k))
	}
	MustExec(t, db, `INSERT INTO sprints(id, project, name, goal, state, start_date, end_date, capacity, created_at) VALUES
		(1, 'a', 'Спринт 3', 'g1', 'planned', '2027-01-01', '2027-01-08', 5, '2026-12-03T05:00:00.000Z'),
		(2, 'b', 'Спринт 3', 'g2', 'planned', '2027-01-01', '2027-01-08', 7, '2026-12-03T06:00:00.000Z'),
		(3, 'a', 'Спринт 4', '', 'planned', '2027-02-01', '2027-02-08', NULL, '2026-12-03T07:00:00.000Z'),
		(4, 'b', 'Спринт 4', '', 'planned', '2027-02-02', '2027-02-09', NULL, '2026-12-03T08:00:00.000Z')`)
	MustExec(t, db, `INSERT INTO sprints(id, project, name, state, start_date, end_date, started_at, completed_at, created_at, scope_points) VALUES
		(5, 'a', 'Спринт 0', 'closed', '2026-11-20', '2026-11-27', 'x', '2026-11-27T05:00:00.000Z', '2026-11-19T05:00:00.000Z', 3),
		(6, 'b', 'Спринт 0', 'closed', '2026-11-20', '2026-11-27', 'x', '2026-11-27T06:00:00.000Z', '2026-11-19T06:00:00.000Z', 2)`)
	MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, sprint, points) VALUES
		(1, 'a1', 'ready', 'a', 'ia', 'x', 'x', 1, 1, 3),
		(2, 'b1', 'ready', 'b', 'ib', 'x', 'x', 1, 2, 5),
		(3, 'a2', 'ready', 'a', 'ic', 'x', 'x', 2, 3, 1),
		(4, 'b2', 'ready', 'b', 'id', 'x', 'x', 2, 4, 1),
		(5, 'a3', 'done', 'a', 'ie', 'x', 'x', 3, 5, 3),
		(6, 'b3', 'done', 'b', 'if', 'x', 'x', 3, 6, 2)`)
	MustExec(t, db, `INSERT INTO sprint_burndown(sprint_id, day, scope, remaining) VALUES (5, '2026-11-21', 3, 3), (6, '2026-11-21', 2, 2)`)
	MustExec(t, db, `INSERT INTO sprint_tasks(sprint_id, task_id, points, category) VALUES (5, 5, 3, 'done'), (6, 6, 2, 'done')`)
	db.Close()

	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v23 → v24: %v", err)
	}
	defer s.Close()
	names := map[int64]string{}
	rows, err := s.DB.Query(`SELECT id, name FROM sprints ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		names[id] = n
	}
	rows.Close()
	if len(names) != 4 || names[1] != "Sprint 3" || names[3] != "Sprint 4" || names[4] != "Sprint 4 (b)" || names[5] != "Sprint 0" {
		t.Fatalf("спринты после слияния: %v", names)
	}
	var capacity int
	var goal string
	s.DB.QueryRow(`SELECT capacity, goal FROM sprints WHERE id = 1`).Scan(&capacity, &goal)
	if capacity != 12 || goal != "g1; g2" {
		t.Errorf("запланированный: capacity %d, цель %q", capacity, goal)
	}
	var in1, in5 int
	s.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE sprint = 1`).Scan(&in1)
	s.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE sprint = 5`).Scan(&in5)
	if in1 != 2 || in5 != 2 {
		t.Errorf("задач в слитых: запланированном %d, закрытом %d", in1, in5)
	}
	var frozen, pts, scope, bd int
	s.DB.QueryRow(`SELECT COUNT(*), COALESCE(SUM(points), 0) FROM sprint_tasks WHERE sprint_id = 5`).Scan(&frozen, &pts)
	s.DB.QueryRow(`SELECT scope_points FROM sprints WHERE id = 5`).Scan(&scope)
	s.DB.QueryRow(`SELECT scope FROM sprint_burndown WHERE sprint_id = 5 AND day = '2026-11-21'`).Scan(&bd)
	if frozen != 2 || pts != 5 || scope != 5 || bd != 5 {
		t.Errorf("закрытый: состав %d (%d SP), scope_points %d, burndown %d", frozen, pts, scope, bd)
	}
	var left int
	s.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE sprint IN (2, 6)`).Scan(&left)
	if left != 0 {
		t.Errorf("задач в исчезнувших спринтах: %d", left)
	}
}
