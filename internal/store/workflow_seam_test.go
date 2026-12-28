package store

import (
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

func TestWorkflowSprintSeam(t *testing.T) {
	doska := DoskaFlow()
	wf := &workflow.Workflow{Statuses: doska.Statuses, Transitions: doska.Transitions}

	if got := wf.InitialStatus(); got == nil || got.Key != "backlog" {
		t.Fatalf("InitialStatus = %v", got)
	}
	if got := wf.InitialStatuses(); len(got) != 1 || got[0].Key != "backlog" {
		t.Fatalf("InitialStatuses = %v", got)
	}
	if got := wf.SprintEnterStatus("backlog"); got != "ready" {
		t.Errorf("enter from backlog = %q", got)
	}
	if got := wf.SprintEnterStatus("review"); got != "" {
		t.Errorf("enter from review = %q", got)
	}
	for _, from := range []string{"ready", "blocked", "waiting_owner"} {
		if k, h := wf.SprintLeaveStatus(from); k != "backlog" || h != nil {
			t.Errorf("leave from %s = %q, %v", from, k, h)
		}
	}
	for _, from := range []string{"in_progress", "review"} {
		k, h := wf.SprintLeaveStatus(from)
		if k != "" || h == nil || h.Label != "To Do" {
			t.Errorf("leave from %s = %q, %v; want hint To Do", from, k, h)
		}
	}

	free := workflow.SeamFlow(nil,
		workflow.WStatus{Key: "b", Category: "backlog"}, workflow.WStatus{Key: "q", Category: "active", Queue: true},
		workflow.WStatus{Key: "w", Category: "active"})
	if free.SprintEnterStatus("b") != "q" {
		t.Error("free: enter")
	}
	if k, _ := free.SprintLeaveStatus("w"); k != "b" {
		t.Errorf("free: leave = %q", k)
	}

	strict := workflow.SeamFlow([]workflow.Transition{{From: "b", To: "x"}, {From: "x", To: "q"}, {From: "q", To: "b"}},
		workflow.WStatus{Key: "b", Category: "backlog"}, workflow.WStatus{Key: "x", Category: "active"},
		workflow.WStatus{Key: "q", Category: "active", Queue: true})
	if strict.SprintEnterStatus("b") != "" || strict.SprintEnterStatus("x") != "q" {
		t.Error("strict: enter")
	}

	noQ := workflow.SeamFlow(nil, workflow.WStatus{Key: "b", Category: "backlog"}, workflow.WStatus{Key: "a", Category: "active"})
	if noQ.SprintEnterStatus("b") != "" {
		t.Error("no queue: enter")
	}

	noBack := workflow.SeamFlow([]workflow.Transition{{From: "b", To: "a"}},
		workflow.WStatus{Key: "b", Category: "backlog"}, workflow.WStatus{Key: "a", Category: "active"})
	if k, h := noBack.SprintLeaveStatus("a"); k != "" || h != nil {
		t.Errorf("no way back = %q, %v", k, h)
	}

	if (&workflow.Workflow{Statuses: []workflow.WStatus{{Key: "a", Category: "active"}}}).InitialStatus() != nil {
		t.Error("InitialStatus without backlog")
	}
}
