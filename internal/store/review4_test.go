package store

import (
	"context"
	"errors"
	"github.com/menkar-dev/doska/internal/issue"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

func TestMigration14CleansFlowAndFlagsWaitingOwner(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v13.db")
	db := MigrateTo(t, path, 13)
	MustExec(t, db, `INSERT INTO flow_daily(project, day, category, tasks, points) VALUES ('nope', '2026-11-01', 'backlog', 3, 0), ('infra', '2026-11-01', 'backlog', 1, 0)`)
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('infra', 'infra', 1, 'x', 'INF', 1)`)
	db.Close()
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v13 → v14: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v13-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
	var orphans, kept int
	s.DB.QueryRow(`SELECT COUNT(*) FROM flow_daily WHERE project = 'nope'`).Scan(&orphans)
	s.DB.QueryRow(`SELECT COUNT(*) FROM flow_daily WHERE project = 'infra'`).Scan(&kept)
	if orphans != 0 || kept != 1 {
		t.Fatalf("сироты %d, свои %d", orphans, kept)
	}
	wf, _ := issue.WorkflowOf(context.Background(), s.WorkflowRepo(), "infra")
	for _, st := range wf.Statuses {
		if st.WaitsOwner != (st.Key == "waiting_owner") {
			t.Fatalf("флаг «ждёт владельца»: %+v", st)
		}
	}
}

func TestWorkflowEditCannotReopenArchived(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "old", Author: "test"})))
	done := Mk(t, s, "сделана в архиве", func(n *NewTask) { n.Project = "old" }, WithStatus("done"))
	Must(t, ErrOnly(s.ArchiveProject(ctx, "old", true, "test")))
	wf, _ := issue.WorkflowOf(context.Background(), s.WorkflowRepo(), "old")
	in := WorkflowInput{Name: wf.Name, Statuses: append([]workflow.WStatus{}, wf.Statuses...), Transitions: wf.Transitions, Author: "test"}
	for i := range in.Statuses {
		if in.Statuses[i].Key == "done" {
			in.Statuses[i].Category = "active"
		}
	}
	_, err := s.SaveWorkflow(ctx, wf.ID, in)
	if !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "OLD-1") || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("переоткрытие архива: %v", err)
	}
	if tk, _ := s.Get(ctx, done); tk.Category != "done" {
		t.Fatalf("задача архива: %+v", tk)
	}
}
