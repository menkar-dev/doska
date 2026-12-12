package store

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

// S6: перенос в проект с другим процессом не оставляет задачу в Backlog внутри спринта.
func TestProjectMoveNeverLeavesBacklogInsideSprintR5S6(t *testing.T) {
	s, cur, _, _ := D46Store(t)
	ctx := context.Background()
	alt, err := s.CreateWorkflow(ctx, WorkflowInput{Name: "Alt", Author: "test", Statuses: []workflow.WStatus{
		{Key: "ready", Label: "Queue", Category: "backlog"},
		{Key: "doing", Label: "Doing", Category: "active"},
		{Key: "done", Label: "Done", Category: "done"},
	}})
	Must(t, err)
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "alt", WorkflowID: alt.ID, Author: "test"})))
	id := D46Task(t, s, "В спринте", "ready", cur)
	_, err = s.Update(ctx, id, Patch{Project: Ptr("alt"), Author: "test"})
	if err == nil || !strings.Contains(err.Error(), "inside a sprint") {
		t.Fatalf("перенос в Backlog внутри спринта: %v", err)
	}
	if tk, _ := s.Get(ctx, id); tk.Project != "doska" || tk.Status != "ready" || tk.SprintID == nil {
		t.Fatalf("задача изменилась: %+v", tk)
	}
	// Явный статус вне Backlog — можно.
	if tk, err := s.Update(ctx, id, Patch{Project: Ptr("alt"), Status: Ptr("doing"), Author: "test"}); err != nil || tk.Status != "doing" || tk.SprintID == nil {
		t.Fatalf("перенос с явным статусом: %v %+v", err, tk)
	}
}
