package main

import (
	"context"
	"testing"
)

func strict3(t *testing.T, s *Store, key string) (int64, *Sprint) {
	t.Helper()
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, WorkflowInput{
		Name: "Строгий " + key,
		Statuses: []WStatus{
			{Key: "backlog", Label: "Backlog", Category: "backlog"},
			{Key: "todo", Label: "To Do", Category: "active", Queue: true},
			{Key: "in_progress", Label: "In Progress", Category: "active"},
			{Key: "done", Label: "Done", Category: "done"},
		},
		Transitions: []Transition{{"backlog", "todo"}, {"todo", "in_progress"}, {"in_progress", "done"}},
		Author:      "test",
	})
	must(t, err)
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: key, WorkflowID: wf.ID, Author: "test"})))
	sp := mkSprint(t, s, key, "S1", 0)
	must(t, errOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	return mk(t, s, "из бэклога", func(n *NewTask) { n.Project = key }), sp
}

// DOSKA-137: «sprint current state in progress» из Backlog в строгом процессе.
// Шаги применяются по порядку (спец §4.4): переход state проверяется из To Do.
func TestDoska137SprintCurrentStateFromBacklog(t *testing.T) {
	for _, dry := range []bool{true, false} {
		name := "apply"
		if dry {
			name = "dry_run"
		}
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			id, _ := strict3(t, s, "strict3")
			res, err := s.ApplyCommand(context.Background(), CommandInput{IDs: []int64{id}, Command: "sprint current state in progress", Author: "claude-qa", DryRun: dry})
			if err != nil {
				t.Fatalf("команда отклонена: %v", err)
			}
			if got := res.Tasks[0].Status; got != "in_progress" {
				t.Errorf("статус после команды %q, ждали in_progress", got)
			}
			if !dry {
				if st := status(t, s, id); st != "in_progress" {
					t.Errorf("в базе %q", st)
				}
				if !logHas(t, s, id, "Спринт: бэклог → S1, Статус: Backlog → To Do, Статус: To Do → In Progress") {
					t.Error("запись журнала без обоих шагов")
				}
			}
		})
	}
}

// Шаг sprint не открывает запрещённый переход: Backlog → To Do → Done не разрешён.
func TestDoska137SprintStepDoesNotBypassWorkflow(t *testing.T) {
	s := newTestStore(t)
	id, _ := strict3(t, s, "strict3")
	_, err := s.ApplyCommand(context.Background(), CommandInput{IDs: []int64{id}, Command: "sprint current state done", Author: "test"})
	if err == nil {
		t.Fatal("To Do → Done должен быть отклонён")
	}
	if st := status(t, s, id); st != "backlog" {
		t.Errorf("статус изменился: %q", st)
	}
}

// Задача уже в спринте: шага sprint нет, поведение прежнее.
func TestDoska137AlreadyInSprintUnchanged(t *testing.T) {
	s := newTestStore(t)
	id, _ := strict3(t, s, "strict3")
	ctx := context.Background()
	_, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id}, Command: "sprint current", Author: "test"})
	must(t, err)
	if st := status(t, s, id); st != "todo" {
		t.Fatalf("после sprint: %q", st)
	}
	_, err = s.ApplyCommand(ctx, CommandInput{IDs: []int64{id}, Command: "sprint current state in progress", Author: "test"})
	must(t, err)
	if st := status(t, s, id); st != "in_progress" {
		t.Errorf("статус %q", st)
	}
	if !logHas(t, s, id, "Статус: To Do → In Progress") {
		t.Error("нет записи о статусе")
	}
}

// Процесс, где прямой Backlog → In Progress разрешён, а To Do → In Progress нет: команда проходит, как до DOSKA-137.
func TestDoska137DirectTransitionStillAllowed(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, WorkflowInput{
		Name: "Прямой",
		Statuses: []WStatus{
			{Key: "backlog", Label: "Backlog", Category: "backlog"},
			{Key: "todo", Label: "To Do", Category: "active", Queue: true},
			{Key: "in_progress", Label: "In Progress", Category: "active"},
			{Key: "done", Label: "Done", Category: "done"},
		},
		Transitions: []Transition{{"backlog", "todo"}, {"backlog", "in_progress"}, {"in_progress", "done"}},
		Author:      "test",
	})
	must(t, err)
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "direct", WorkflowID: wf.ID, Author: "test"})))
	sp := mkSprint(t, s, "direct", "S1", 0)
	must(t, errOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	id := mk(t, s, "из бэклога", func(n *NewTask) { n.Project = "direct" })
	if _, err := s.ApplyCommand(ctx, CommandInput{IDs: []int64{id}, Command: "sprint current state in progress", Author: "test"}); err != nil {
		t.Fatalf("прямой переход отклонён: %v", err)
	}
	if st := status(t, s, id); st != "in_progress" {
		t.Errorf("статус %q, ожидали in_progress", st)
	}
}
