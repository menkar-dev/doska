package main

import (
	"context"
	"strings"
	"testing"
)

// DOSKA-136: dry_run команды отдаёт задачи «после» без decorate — теги, родитель
// и priority_label пусты, хотя GET отдаёт их.
func TestDoska136DryRunTasksAreDecorated(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	must(t, errOnly(s.CreateLabel(ctx, LabelInput{Key: "ui", Author: "test"})))
	epic := mk(t, s, "эпик", func(n *NewTask) { n.Project = "infra"; n.Type = "epic" })
	id := mk(t, s, "задача", func(n *NewTask) { n.Project = "infra"; n.Tags = []string{"ui"}; n.Priority = "P2" })
	must(t, s.Link(ctx, epic, "parent_of", id, "test"))

	want, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if want.Parent != epic || len(want.Tags) != 1 || want.PriorityLabel != "P2" {
		t.Fatalf("исходная GET-форма неожиданна: parent=%d tags=%v label=%q", want.Parent, want.Tags, want.PriorityLabel)
	}

	res, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id}, Command: "priority P1", Author: "claude-qa", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	got := res.Tasks[0]
	if got.Priority != 1 {
		t.Errorf("dry-run не применил приоритет: %d", got.Priority)
	}
	if got.Parent != epic {
		t.Errorf("dry-run: parent=%d, ждали %d", got.Parent, epic)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "ui" {
		t.Errorf("dry-run: tags=%v, ждали [ui]", got.Tags)
	}
	if got.PriorityLabel != "P1" {
		t.Errorf("dry-run: priority_label=%q, ждали P1", got.PriorityLabel)
	}
}


// Сообщение об отказе в переходе: сначала процесс, затем «из» и «в».
func TestTransitionErrMessageOrder(t *testing.T) {
	w := &Workflow{Name: "Строгий3", Statuses: []WStatus{
		{Key: "backlog", Label: "Backlog"}, {Key: "in_progress", Label: "In Progress"},
	}, Transitions: []Transition{{From: "in_progress", To: "backlog"}}}
	got := w.transitionErr("backlog", "in_progress").Error()
	want := `workflow "Строгий3" does not allow the transition "Backlog" → "In Progress"; from "Backlog" allowed: `
	if !strings.Contains(got, want) {
		t.Errorf("текст отказа: %q, ждали префикс %q", got, want)
	}
}
