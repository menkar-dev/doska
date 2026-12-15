package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func taskStatusID(t *testing.T, s *Store, task int64) int64 {
	t.Helper()
	var id int64
	if err := s.DB.QueryRow(`SELECT status_id FROM tasks WHERE id = ?`, task).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Слой статусов отдаёт статус по номеру, по (процесс, ключ) и статусы процесса проекта в порядке процесса.
func TestStatusesLayer(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	sts := s.Statuses()

	all, err := sts.All(ctx)
	Must(t, err)
	if len(all) == 0 {
		t.Fatal("нет статусов")
	}
	seen := map[int64]bool{}
	for _, st := range all {
		if st.ID == 0 || seen[st.ID] {
			t.Fatalf("номер статуса пуст или повторён: %+v", st)
		}
		seen[st.ID] = true
		byID, ok, err := sts.ByID(ctx, st.ID)
		if err != nil || !ok || byID.Key != st.Key || byID.WorkflowID != st.WorkflowID {
			t.Fatalf("ByID(%d): %+v %v %v", st.ID, byID, ok, err)
		}
		byKey, ok, err := sts.ByKey(ctx, st.WorkflowID, st.Key)
		if err != nil || !ok || byKey.ID != st.ID {
			t.Fatalf("ByKey(%d, %s): %+v %v %v", st.WorkflowID, st.Key, byKey, ok, err)
		}
	}
	if _, ok, err := sts.ByID(ctx, 1<<40); ok || err != nil {
		t.Fatalf("несуществующий номер: %v %v", ok, err)
	}
	if _, ok, err := sts.ByKey(ctx, 1, "нет_такого"); ok || err != nil {
		t.Fatalf("несуществующий ключ: %v %v", ok, err)
	}

	of, err := sts.OfProject(ctx, "strict")
	Must(t, err)
	if len(of) == 0 {
		t.Fatal("у проекта strict нет статусов")
	}
	for i, st := range of {
		if st.WorkflowID != of[0].WorkflowID || (i > 0 && st.Pos < of[i-1].Pos) {
			t.Fatalf("статусы проекта вразнобой: %+v", of)
		}
	}
	if none, err := sts.OfProject(ctx, "нет-проекта"); err != nil || len(none) != 0 {
		t.Fatalf("статусы несуществующего проекта: %v %v", none, err)
	}
	live, err := sts.OfLiveProjects(ctx)
	Must(t, err)
	if len(live) == 0 || len(live) > len(all) {
		t.Fatalf("статусы живых проектов: %d из %d", len(live), len(all))
	}
}

// status_id следует за статусом и проектом: правка статуса, перенос в проект другого процесса и смена процесса проекта.
func TestStatusIDFollowsStatusAndProject(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	sts := s.Statuses()
	id := Mk(t, s, "задача", func(n *NewTask) { n.Project = "infra" })

	want := func(project, key string) {
		t.Helper()
		of, err := sts.OfProject(ctx, project)
		Must(t, err)
		for _, st := range of {
			if st.Key == key {
				if got := taskStatusID(t, s, id); got != st.ID {
					t.Fatalf("status_id = %d, ждали %d (%s в %s)", got, st.ID, key, project)
				}
				return
			}
		}
		t.Fatalf("в проекте %s нет статуса %s", project, key)
	}
	want("infra", "todo")
	SetStatus(t, s, id, "in_progress")
	want("infra", "in_progress")

	p := "strict"
	if _, err := s.Update(ctx, id, Patch{Project: &p, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	var key string
	Must(t, s.DB.QueryRow(`SELECT status_key FROM task_state WHERE task_id = ?`, id).Scan(&key))
	want("strict", key)

	var n int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM task_state WHERE task_id = ? AND status_key = ?`, id, key).Scan(&n))
	if n != 1 {
		t.Fatalf("task_state не видит статус по номеру: %d", n)
	}
}

// Мимо кода задача не ложится без проекта, без статуса и в статус чужого процесса; через код — только в статус из
// процесса её проекта.
func TestTaskNeedsProjectAndKnownStatus(t *testing.T) {
	s, _ := FlowStore(t)
	ctx := context.Background()
	const ins = `INSERT INTO tasks(title, status_id, project, rank, created_at, updated_at) VALUES ('x', ?, ?, ?, '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`
	ok, _, err := s.Statuses().ByKey(ctx, 1, "todo")
	Must(t, err)
	if _, found, _ := s.Statuses().ByKey(ctx, 1, "нет_такого"); found {
		t.Fatal("статус «нет_такого» не должен существовать")
	}
	for i, c := range []struct {
		status  any
		project string
	}{{ok.ID, ""}, {ok.ID, "нет-такого"}, {nil, "infra"}, {int64(1 << 40), "infra"}} {
		if _, err := s.DB.Exec(ins, c.status, c.project, "r"+string(rune('a'+i))); err == nil {
			t.Errorf("принята задача status_id=%v project=%q", c.status, c.project)
		}
	}
	if _, err := s.DB.Exec(ins, ok.ID, "infra", "rz"); err != nil {
		t.Fatalf("законная задача: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE tasks SET status_id = NULL`); err == nil {
		t.Error("задача без статуса принята правкой")
	}

	// Слой статусов проекта: ключ чужого процесса и несуществующий отказываются записью.
	id := Mk(t, s, "задача", func(n *NewTask) { n.Project = "strict" })
	for _, st := range []string{"todo", "нет_такого"} {
		if err := s.Write(ctx, func(tx Tx) error {
			return s.taskTx(tx, tx).SetStatus(ctx, id, st, nil)
		}); !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("статус %q в проекте strict: %v", st, err)
		}
	}
	if Status(t, s, id) != "new" {
		t.Fatalf("отказ записи изменил статус: %s", Status(t, s, id))
	}
}

// Смена процесса проекта: статус с тем же ключом переезжает на номер нового процесса сразу, остальные — переездом
// с картой; у задачи не остаётся статуса прежнего процесса.
func TestProjectWorkflowChangeRemapsStatusIDs(t *testing.T) {
	s, wf := FlowStore(t)
	ctx := context.Background()
	a := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	b := Mk(t, s, "b", func(n *NewTask) { n.Project = "infra" })
	SetStatus(t, s, b, "in_progress")
	if _, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: wf.ID,
		Mapping: map[string]string{"todo": "new", "in_progress": "doing"}, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{a: "new", b: "doing"} {
		var key string
		var wid int64
		Must(t, s.DB.QueryRow(`SELECT st.status_key, ws.workflow_id FROM task_state st JOIN workflow_statuses ws ON ws.id = st.status_id
			WHERE st.task_id = ?`, id).Scan(&key, &wid))
		if key != want || wid != wf.ID {
			t.Fatalf("задача %d: статус %s в процессе %d, ждали %s в %d", id, key, wid, want, wf.ID)
		}
	}
	// Назад: «Строгий» → стандартный; общих ключей нет, всё едет картой, номера прежнего процесса не остаются.
	def, err := s.WorkflowRepo().DefaultWorkflowID(ctx)
	Must(t, err)
	if _, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: def,
		Mapping: map[string]string{"new": "todo", "doing": "in_progress"}, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	var stray int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM tasks t JOIN projects p ON p.key = t.project JOIN workflow_statuses ws ON ws.id = t.status_id
		WHERE ws.workflow_id <> p.workflow_id`).Scan(&stray))
	if stray != 0 {
		t.Fatalf("задач в статусе чужого процесса: %d", stray)
	}
}

// Номер удалённого статуса не достаётся новому: на него могут ссылаться записи, которые хранят номер.
func TestStatusIDNotReused(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	const add = `INSERT INTO workflow_statuses(workflow_id, key, label, category, pos) VALUES (1, ?, ?, 'active', 99)`
	Must(t, func() error { _, err := s.DB.Exec(add, "tmp_a", "A"); return err }())
	a, ok, err := s.Statuses().ByKey(ctx, 1, "tmp_a")
	Must(t, err)
	if !ok {
		t.Fatal("статус не создан")
	}
	if _, err := s.DB.Exec(`DELETE FROM workflow_statuses WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}
	Must(t, func() error { _, err := s.DB.Exec(add, "tmp_b", "B"); return err }())
	b, _, err := s.Statuses().ByKey(ctx, 1, "tmp_b")
	Must(t, err)
	if b.ID == a.ID {
		t.Fatalf("номер %d выдан повторно", a.ID)
	}
}

func openV30(t *testing.T, setup func(db *sql.DB)) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "v30.db")
	db := MigrateTo(t, path, 30)
	setup(db)
	db.Close()
	return path, filepath.Join(dir, "backups")
}

// Миграция №31 на базе v30: номера выданы, status_id заполнен, task_state читает по номеру; повторный накат безвреден.
func TestMigration31FillsStatusIDs(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite и файл базы")
	path, backups := openV30(t, func(db *sql.DB) {
		MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'p', 1, 'x'), ('q', 'q', 1, 'x')`)
		MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at) VALUES
			(1, 'a', 'todo', 'p', 'a', 'x', 'x'), (2, 'b', 'done', 'p', 'b', 'x', 'x'), (3, 'c', 'in_progress', 'q', 'c', 'x', 'x')`)
	})
	s, err := OpenFile(t, path, 0, backups)
	Must(t, err)
	var nulls, rows, mismatch int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE status_id IS NULL`).Scan(&nulls))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM task_state`).Scan(&rows))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM task_state WHERE (task_id = 1 AND status_key <> 'todo') OR (task_id = 2 AND status_key <> 'done') OR (task_id = 3 AND status_key <> 'in_progress')`).Scan(&mismatch))
	if nulls != 0 || rows != 3 || mismatch != 0 {
		t.Fatalf("после №31: без номера %d, строк в task_state %d, расхождений %d", nulls, rows, mismatch)
	}
	Must(t, s.Close())

	// Откат user_version на ручной правке не должен ронять повторный накат.
	s2, err := OpenFile(t, path, 0, backups)
	Must(t, err)
	MustExec(t, s2.DB, `PRAGMA user_version = 30`)
	Must(t, s2.Close())
	s3, err := OpenFile(t, path, 0, backups)
	if err != nil {
		t.Fatalf("повторный накат №31: %v", err)
	}
	defer s3.Close()
	Must(t, s3.DB.QueryRow(`SELECT COUNT(*) FROM task_state`).Scan(&rows))
	if rows != 3 {
		t.Fatalf("после повторного наката в task_state %d строк", rows)
	}
}

// Задача без проекта или в статусе вне процесса проекта — отказ миграции с понятным текстом; база остаётся на v30.
func TestMigration31RefusesUnplacedTasks(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite и файл базы")
	for name, ins := range map[string]string{
		"без проекта":         `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at) VALUES (7, 'a', 'todo', '', 'a', 'x', 'x')`,
		"статус вне процесса": `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at) VALUES (7, 'a', 'нет_такого', 'p', 'a', 'x', 'x')`,
	} {
		path, backups := openV30(t, func(db *sql.DB) {
			MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'p', 1, 'x')`)
			MustExec(t, db, ins)
		})
		_, err := OpenFile(t, path, 0, backups)
		if err == nil || !strings.Contains(err.Error(), "миграция №31 отказана") || !strings.Contains(err.Error(), "[7]") {
			t.Fatalf("%s: ждали отказ с id задачи, получили %v", name, err)
		}
		raw, err := sql.Open("sqlite", "file:"+path)
		Must(t, err)
		var v, n int
		Must(t, raw.QueryRow(`PRAGMA user_version`).Scan(&v))
		Must(t, raw.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&n))
		raw.Close()
		if v != 30 || n != 1 {
			t.Fatalf("%s: база после отказа: v%d, задач %d — ждали v30 и 1", name, v, n)
		}
	}
}
