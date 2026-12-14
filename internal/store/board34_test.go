package store

import (
	"context"
	"errors"
	"github.com/menkar-dev/doska/internal/issue"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

func TestQueueFlagOnlyForActive(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	wf, _ := issue.WorkflowOf(context.Background(), s.WorkflowRepo(), "infra")
	in := WorkflowInput{Name: wf.Name, Statuses: append([]workflow.WStatus{}, wf.Statuses...), Transitions: wf.Transitions, Author: "test"}
	for i := range in.Statuses {
		if in.Statuses[i].Key == "waiting_owner" {
			in.Statuses[i].Queue = true
		}
	}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "only for statuses of category active") {
		t.Fatalf("очередь у waiting: %v", err)
	}
	wf = WithReady(t, s, "infra", true)
	if st := wf.Status("ready"); st == nil || !st.Queue || st.Category != "active" {
		t.Fatalf("ready: %+v", st)
	}
	// Копия процесса несёт флаг.
	cp, err := s.CreateWorkflow(ctx, WorkflowInput{Name: "Копия", CopyFrom: wf.ID, Author: "test"})
	if err != nil || cp.Status("ready") == nil || !cp.Status("ready").Queue {
		t.Fatalf("копия: %v %+v", err, cp)
	}
}

func TestMigration23FlagsReadyAsQueue(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v22.db")
	db := MigrateTo(t, path, 22)
	today := time.Now().Format(DateLayout)
	// Как на живой доске: ready перенесён в active, в нём задачи.
	MustExec(t, db, `UPDATE workflow_statuses SET pos = pos + 1 WHERE workflow_id = 1 AND pos >= 1`)
	MustExec(t, db, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, pos) VALUES (1, 'ready', 'Готова к работе', '', 'active', 1)`)
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('p', 'p', 1, 'x', 'PP', 4)`)
	MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq) VALUES
		(1, 'готова', 'ready', 'p', 'ia', 'x', 'x', 1),
		(2, 'готова', 'ready', 'p', 'ib', 'x', 'x', 2),
		(3, 'в работе', 'in_progress', 'p', 'ic', 'x', 'x', 3)`)
	MustExec(t, db, `INSERT INTO flow_daily(project, day, category, tasks, points) VALUES ('p', ?, 'active', 3, 0), ('p', '2026-01-01', 'active', 3, 0)`, today)
	db.Close()
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v22 → v23: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v22-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
	wf, _ := issue.WorkflowOf(context.Background(), s.WorkflowRepo(), "p")
	for _, st := range wf.Statuses {
		if st.Queue != (st.Key == "ready") {
			t.Fatalf("флаг очереди: %+v", st)
		}
	}
	if st := wf.Status("ready"); st.Category != "active" {
		t.Fatalf("категорию не трогаем: %+v", st)
	}
	var act, q, old int
	s.DB.QueryRow(`SELECT tasks FROM flow_daily WHERE project = 'p' AND day = ? AND category = 'active'`, today).Scan(&act)
	s.DB.QueryRow(`SELECT tasks FROM flow_daily WHERE project = 'p' AND day = ? AND category = 'queue'`, today).Scan(&q)
	s.DB.QueryRow(`SELECT tasks FROM flow_daily WHERE project = 'p' AND day = '2026-01-01' AND category = 'active'`).Scan(&old)
	if act != 1 || q != 2 || old != 3 {
		t.Fatalf("срез сегодня: active %d, queue %d; прошлый день %d", act, q, old)
	}
}
