package workflow

import (
	"strings"
	"testing"
)

// Сообщение об отказе в переходе: сначала процесс, затем «из» и «в».
func TestTransitionErrMessageOrder(t *testing.T) {
	w := &Workflow{Name: "Строгий3", Statuses: []WStatus{
		{Key: "backlog", Label: "Backlog"}, {Key: "in_progress", Label: "In Progress"},
	}, Transitions: []Transition{{From: "in_progress", To: "backlog"}}}
	got := w.TransitionErr("backlog", "in_progress").Error()
	want := `workflow "Строгий3" does not allow the transition "Backlog" → "In Progress"; from "Backlog" allowed: `
	if !strings.Contains(got, want) {
		t.Errorf("текст отказа: %q, ждали префикс %q", got, want)
	}
}
