//go:build testkit

package store

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

// DoskaFlow — процесс как у «Doska»: To Do — первый статус категории active,
// в бэклог возвращаются только из To Do, Blocked и Waiting for Owner.
func DoskaFlow() WorkflowInput {
	return WorkflowInput{
		Name: "Doska test",
		Statuses: []workflow.WStatus{
			{Key: "backlog", Label: "Backlog", Category: "backlog"},
			{Key: "ready", Label: "To Do", Category: "active", Queue: true},
			{Key: "in_progress", Label: "In Progress", Category: "active"},
			{Key: "review", Label: "Code Review", Category: "active"},
			{Key: "blocked", Label: "Blocked", Category: "waiting"},
			{Key: "waiting_owner", Label: "Waiting for Owner", Category: "waiting", WaitsOwner: true},
			{Key: "done", Label: "Done", Category: "done"},
			{Key: "cancelled", Label: "Won't Do", Category: "cancelled"},
		},
		Transitions: []workflow.Transition{
			{From: "backlog", To: "ready"}, {From: "ready", To: "backlog"}, {From: "ready", To: "in_progress"}, {From: "in_progress", To: "ready"},
			{From: "in_progress", To: "review"}, {From: "review", To: "in_progress"}, {From: "review", To: "done"}, {From: "in_progress", To: "done"},
			{From: "in_progress", To: "blocked"}, {From: "blocked", To: "in_progress"}, {From: "blocked", To: "backlog"}, {From: "ready", To: "blocked"},
			{From: "ready", To: "waiting_owner"}, {From: "waiting_owner", To: "ready"}, {From: "waiting_owner", To: "backlog"},
			{From: "backlog", To: "cancelled"}, {From: "ready", To: "cancelled"},
		},
		Author: "test",
	}
}

// D46Store — проект doska на процессе doskaFlow, идущий спринт «Sprint 4» и
// запланированные «Sprint 6» (позже) и «Sprint 5» (раньше).
func D46Store(t *testing.T) (*Store, *Sprint, *Sprint, *Sprint) {
	t.Helper()
	s := NewTestStore(t)
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, DoskaFlow())
	Must(t, err)
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "doska", WorkflowID: wf.ID, Author: "test"})))
	cur := MkSprint(t, s, "doska", "Sprint 4", 20)
	Must(t, ErrOnly(s.StartSprint(ctx, cur.ID, SprintInput{Author: "test"})))
	later, err := s.CreateSprint(ctx, SprintInput{Name: Ptr("Sprint 6"), StartDate: Ptr("2027-01-10"), Author: "test"})
	Must(t, err)
	next, err := s.CreateSprint(ctx, SprintInput{Name: Ptr("Sprint 5"), StartDate: Ptr("2026-12-20"), Author: "test"})
	Must(t, err)
	return s, cur, next, later
}

func D46Task(t *testing.T, s *Store, title, status string, sprint *Sprint) int64 {
	t.Helper()
	id := Mk(t, s, title, func(n *NewTask) { n.Project = "doska"; n.Points = PtrInt(3) })
	if sprint != nil {
		Must(t, ErrOnly(s.Update(context.Background(), id, Patch{Sprint: Ptr(Itoa(sprint.ID)), Author: "test"})))
	}
	for _, st := range map[string][]string{
		"backlog": nil, "ready": nil,
		"in_progress": {"in_progress"}, "review": {"in_progress", "review"},
		"blocked": {"blocked"}, "waiting_owner": {"waiting_owner"}, "done": {"in_progress", "done"},
	}[status] {
		SetStatus(t, s, id, st)
	}
	return id
}
