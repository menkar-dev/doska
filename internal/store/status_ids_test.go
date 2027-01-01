package store

import (
	"context"
	"errors"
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

// Entries that store the number may refer to it.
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
