package workflow

import "testing"

func TestSprintQueue(t *testing.T) {
	flow := func(queue, reachable bool, project string) *Workflow {
		w := &Workflow{Project: project, Statuses: []WStatus{
			{Key: "to_do", Category: "backlog"}, {Key: "ready", Category: "active", Queue: queue},
			{Key: "doing", Category: "active"}, {Key: "done", Category: "done"},
		}, Transitions: []Transition{{From: "ready", To: "doing"}, {From: "doing", To: "to_do"}, {From: "to_do", To: "doing"}}}
		if reachable {
			w.Transitions = append(w.Transitions, Transition{From: "to_do", To: "ready"})
		}
		return w
	}
	for _, c := range []struct {
		name                string
		w                   *Workflow
		queue, out, noQueue bool
	}{
		{"no queue", flow(false, true, ""), true, false, true},
		{"a queue", flow(true, true, ""), false, true, false},
		{"a queue out of reach", flow(true, false, ""), true, false, true},
		{"own columns of a simple project", flow(false, true, "fair"), false, false, false},
	} {
		st := c.w.Status("to_do")
		if got := c.w.SprintQueue(st); got != c.queue {
			t.Errorf("%s: the backlog status is a queue of sprints: %v", c.name, got)
		}
		if got := c.w.OutOfSprint(st); got != c.out {
			t.Errorf("%s: the backlog status is out of sprints: %v", c.name, got)
		}
		if got := c.w.NoQueue(); got != c.noQueue {
			t.Errorf("%s: no queue: %v", c.name, got)
		}
		if c.w.SprintQueue(c.w.Status("doing")) {
			t.Errorf("%s: a started status is taken for the queue", c.name)
		}
	}
	if (&Workflow{}).NoQueue() {
		t.Error("a workflow with no statuses")
	}
}
