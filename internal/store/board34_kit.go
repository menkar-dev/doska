//go:build !prod

package store

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// «Готова к работе» стоит в категории active (колонка доски), но «в работе» не
// считается — флаг очереди у статуса.

// WithReady — процессу проекта добавляется статус ready (active) с флагом
// очереди сразу за бэклогом; переходы в тестовом процессе свободные.
func WithReady(t *testing.T, s *Store, project string, queue bool) *workflow.Workflow {
	t.Helper()
	ctx := context.Background()
	wf, err := issue.WorkflowOf(ctx, s.WorkflowRepo(), project)
	if err != nil {
		t.Fatal(err)
	}
	in := WorkflowInput{Name: wf.Name, Transitions: wf.Transitions, Author: "test"}
	for _, st := range wf.Statuses {
		if st.Key == "ready" {
			continue
		}
		in.Statuses = append(in.Statuses, st)
		if st.Key == "todo" {
			in.Statuses = append(in.Statuses, workflow.WStatus{Key: "ready", Label: "Готова к работе", Color: "#74c0fc", Category: "active", Queue: queue})
		}
	}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil {
		t.Fatal(err)
	}
	wf, _ = issue.WorkflowOf(ctx, s.WorkflowRepo(), project)
	return wf
}
