package jql

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

func strict3(t *testing.T, s *store.Store, key string) (int64, *store.Sprint) {
	t.Helper()
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{
		Name: "Строгий " + key,
		Statuses: []workflow.WStatus{
			{Key: "backlog", Label: "Backlog", Category: "backlog"},
			{Key: "todo", Label: "To Do", Category: "active", Queue: true},
			{Key: "in_progress", Label: "In Progress", Category: "active"},
			{Key: "done", Label: "Done", Category: "done"},
		},
		Transitions: []workflow.Transition{{From: "backlog", To: "todo"}, {From: "todo", To: "in_progress"}, {From: "in_progress", To: "done"}},
		Author:      "test",
	})
	store.Must(t, err)
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: key, WorkflowID: wf.ID, Author: "test"})))
	sp := store.MkSprint(t, s, key, "S1", 0)
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, sp.ID, store.SprintInput{Author: "test"})))
	return store.Mk(t, s, "из бэклога", func(n *store.NewTask) { n.Project = key }), sp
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
			s := store.NewTestStore(t)
			id, _ := strict3(t, s, "strict3")
			res, err := suggester(s).ApplyCommand(context.Background(), CommandInput{IDs: []int64{id}, Command: "sprint current state in progress", Author: "claude-qa", DryRun: dry}, s.BulkEdit)
			if err != nil {
				t.Fatalf("команда отклонена: %v", err)
			}
			if got := res.Tasks[0].Status; got != "in_progress" {
				t.Errorf("статус после команды %q, ждали in_progress", got)
			}
			if !dry {
				if st := store.Status(t, s, id); st != "in_progress" {
					t.Errorf("в базе %q", st)
				}
				if !store.LogHas(t, s, id, "Sprint: backlog → S1, State: Backlog → To Do, State: To Do → In Progress") {
					t.Error("запись журнала без обоих шагов")
				}
			}
		})
	}
}

// Шаг sprint не открывает запрещённый переход: Backlog → To Do → Done не разрешён.
func TestDoska137SprintStepDoesNotBypassWorkflow(t *testing.T) {
	s := store.NewTestStore(t)
	id, _ := strict3(t, s, "strict3")
	_, err := suggester(s).ApplyCommand(context.Background(), CommandInput{IDs: []int64{id}, Command: "sprint current state done", Author: "test"}, s.BulkEdit)
	if err == nil {
		t.Fatal("To Do → Done должен быть отклонён")
	}
	if st := store.Status(t, s, id); st != "backlog" {
		t.Errorf("статус изменился: %q", st)
	}
}

// Задача уже в спринте: шага sprint нет, поведение прежнее.
func TestDoska137AlreadyInSprintUnchanged(t *testing.T) {
	s := store.NewTestStore(t)
	id, _ := strict3(t, s, "strict3")
	ctx := context.Background()
	_, err := suggester(s).ApplyCommand(ctx, CommandInput{IDs: []int64{id}, Command: "sprint current", Author: "test"}, s.BulkEdit)
	store.Must(t, err)
	if st := store.Status(t, s, id); st != "todo" {
		t.Fatalf("после sprint: %q", st)
	}
	_, err = suggester(s).ApplyCommand(ctx, CommandInput{IDs: []int64{id}, Command: "sprint current state in progress", Author: "test"}, s.BulkEdit)
	store.Must(t, err)
	if st := store.Status(t, s, id); st != "in_progress" {
		t.Errorf("статус %q", st)
	}
	if !store.LogHas(t, s, id, "State: To Do → In Progress") {
		t.Error("нет записи о статусе")
	}
}

// Процесс, где прямой Backlog → In Progress разрешён, а To Do → In Progress нет: команда проходит, как до DOSKA-137.
func TestDoska137DirectTransitionStillAllowed(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{
		Name: "Прямой",
		Statuses: []workflow.WStatus{
			{Key: "backlog", Label: "Backlog", Category: "backlog"},
			{Key: "todo", Label: "To Do", Category: "active", Queue: true},
			{Key: "in_progress", Label: "In Progress", Category: "active"},
			{Key: "done", Label: "Done", Category: "done"},
		},
		Transitions: []workflow.Transition{{From: "backlog", To: "todo"}, {From: "backlog", To: "in_progress"}, {From: "in_progress", To: "done"}},
		Author:      "test",
	})
	store.Must(t, err)
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "direct", WorkflowID: wf.ID, Author: "test"})))
	sp := store.MkSprint(t, s, "direct", "S1", 0)
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, sp.ID, store.SprintInput{Author: "test"})))
	id := store.Mk(t, s, "из бэклога", func(n *store.NewTask) { n.Project = "direct" })
	if _, err := suggester(s).ApplyCommand(ctx, CommandInput{IDs: []int64{id}, Command: "sprint current state in progress", Author: "test"}, s.BulkEdit); err != nil {
		t.Fatalf("прямой переход отклонён: %v", err)
	}
	if st := store.Status(t, s, id); st != "in_progress" {
		t.Errorf("статус %q, ожидали in_progress", st)
	}
}
