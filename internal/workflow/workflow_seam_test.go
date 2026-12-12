package workflow

import (
	"testing"
)

// Порядок выбора — как в sprintMoveStatus до выноса (f5e5e84).
func TestWorkflowSprintSeamOrder(t *testing.T) {
	// hint: сначала из active, даже если waiting стоит в списке раньше.
	hintActive := SeamFlow([]Transition{{"x", "a"}, {"w", "b"}, {"a", "b"}},
		WStatus{Key: "b", Category: "backlog"}, WStatus{Key: "w", Category: "waiting"},
		WStatus{Key: "x", Category: "active"}, WStatus{Key: "a", Category: "active"})
	if k, h := hintActive.SprintLeaveStatus("x"); k != "" || h == nil || h.Key != "a" {
		t.Errorf("hint active-first = %q, %v", k, h)
	}
	// hint только из waiting.
	hintWaiting := SeamFlow([]Transition{{"x", "w"}, {"w", "b"}},
		WStatus{Key: "b", Category: "backlog"}, WStatus{Key: "x", Category: "active"},
		WStatus{Key: "w", Category: "waiting"})
	if k, h := hintWaiting.SprintLeaveStatus("x"); k != "" || h == nil || h.Key != "w" {
		t.Errorf("hint waiting = %q, %v", k, h)
	}
	// Два backlog — первый.
	twoBacklogs := SeamFlow(nil,
		WStatus{Key: "b1", Category: "backlog"}, WStatus{Key: "b2", Category: "backlog"},
		WStatus{Key: "a", Category: "active"})
	if k, _ := twoBacklogs.SprintLeaveStatus("a"); k != "b1" {
		t.Errorf("two backlogs leave = %q", k)
	}
	if got := twoBacklogs.InitialStatus(); got == nil || got.Key != "b1" {
		t.Errorf("two backlogs initial = %v", got)
	}
	// Две очереди — первая, куда пускает процесс.
	sts := []WStatus{{Key: "b", Category: "backlog"},
		{Key: "q1", Category: "active", Queue: true}, {Key: "q2", Category: "active", Queue: true}}
	if got := SeamFlow(nil, sts...).SprintEnterStatus("b"); got != "q1" {
		t.Errorf("two queues free = %q", got)
	}
	if got := SeamFlow([]Transition{{"b", "q2"}}, sts...).SprintEnterStatus("b"); got != "q2" {
		t.Errorf("two queues strict = %q", got)
	}
}
