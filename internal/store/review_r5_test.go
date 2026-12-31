package store

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

// altFlow has the key of the queue of DoskaFlow for its backlog status; with queue it has a queue of its own.
func altFlow(queue bool) WorkflowInput {
	st := []workflow.WStatus{{Key: "ready", Label: "Queue", Category: "backlog"}}
	if queue {
		st = append(st, workflow.WStatus{Key: "next", Label: "Next", Category: "active", Queue: true})
	}
	st = append(st, workflow.WStatus{Key: "doing", Label: "Doing", Category: "active"}, workflow.WStatus{Key: "done", Label: "Done", Category: "done"})
	return WorkflowInput{Name: "Alt", Author: "test", Statuses: st}
}

// Without a queue the backlog status is where an issue of a sprint waits, so it comes with its sprint.
func TestProjectMoveIntoWorkflowWithoutQueueKeepsSprint(t *testing.T) {
	s, cur, _, _ := D46Store(t)
	ctx := context.Background()
	alt, err := s.CreateWorkflow(ctx, altFlow(false))
	Must(t, err)
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "alt", WorkflowID: alt.ID, Author: "test"})))
	id := D46Task(t, s, "In the sprint", "ready", cur)
	tk, err := s.Update(ctx, id, Patch{Project: Ptr("alt"), Author: "test"})
	if err != nil || tk.Project != "alt" || tk.Status != "ready" || tk.Category != "backlog" || tk.SprintID == nil || *tk.SprintID != cur.ID {
		t.Fatalf("%v %+v", err, tk)
	}
}

func TestProjectMoveNeverLeavesBacklogInsideSprintR5S6(t *testing.T) {
	s, cur, _, _ := D46Store(t)
	ctx := context.Background()
	alt, err := s.CreateWorkflow(ctx, altFlow(true))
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
	if tk, err := s.Update(ctx, id, Patch{Project: Ptr("alt"), Status: Ptr("doing"), Author: "test"}); err != nil || tk.Status != "doing" || tk.SprintID == nil {
		t.Fatalf("перенос с явным статусом: %v %+v", err, tk)
	}
}
