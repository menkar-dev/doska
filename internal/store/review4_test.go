package store

import (
	"context"
	"errors"
	"github.com/menkar-dev/doska/internal/issue"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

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
