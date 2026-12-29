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
	cp, err := s.CreateWorkflow(ctx, WorkflowInput{Name: "Копия", CopyFrom: wf.ID, Author: "test"})
	if err != nil || cp.Status("ready") == nil || !cp.Status("ready").Queue {
		t.Fatalf("копия: %v %+v", err, cp)
	}
}
