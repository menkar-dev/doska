package store

import (
	"context"
	"github.com/menkar-dev/doska/internal/issue"
	"strings"
	"testing"
)

// Ревью r4, S1: перенос задачи в другой проект спринт не меняет (он общий) и правило
// «спринт ⇔ статус» не запускает — статус остаётся, отказа нет.
func TestProjectMoveSkipsSprintRuleR4S1(t *testing.T) {
	s, cur, _, _ := D46Store(t)
	ctx := context.Background()
	wf, _ := issue.WorkflowOf(context.Background(), s.WorkflowRepo(), "doska")
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "doska2", WorkflowID: wf.ID, Author: "test"})))
	for _, st := range []string{"in_progress", "ready"} {
		id := D46Task(t, s, "t "+st, st, cur)
		tk, err := s.Update(ctx, id, Patch{Project: Ptr("doska2"), Author: "test"})
		if err != nil || tk.Status != st || tk.SprintID == nil || tk.Project != "doska2" {
			t.Fatalf("перенос %s: %v %+v", st, err, tk)
		}
	}
}

// S2: удаление запланированного спринта — To Do уходит в Backlog, как при завершении.
func TestDeleteSprintAppliesRuleR4S2(t *testing.T) {
	s, _, next, _ := D46Store(t)
	ctx := context.Background()
	id := D46Task(t, s, "в планируемом", "ready", next)
	Must(t, s.DeleteSprint(ctx, next.ID, 1, "test"))
	tk, _ := s.Get(ctx, id)
	if tk.SprintID != nil || tk.Status != "backlog" || !LogHas(t, s, id, "State: To Do → Backlog") {
		t.Fatalf("после удаления спринта: %+v", tk)
	}
}

// S3: явный статус не обходит замки спринта.
func TestExplicitStatusKeepsSprintLocksR4S3(t *testing.T) {
	s, cur, next, _ := D46Store(t)
	ctx := context.Background()
	wip := D46Task(t, s, "в работе", "in_progress", cur)
	// тот же статус не отключает правило: начатую не вынуть
	if _, err := s.Update(ctx, wip, Patch{Sprint: Ptr(""), Status: Ptr("in_progress"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "move it to To Do first") {
		t.Fatalf("тот же статус + снятие спринта: %v", err)
	}
	// «закрыть и выйти» из идущего спринта
	if _, err := s.Update(ctx, wip, Patch{Sprint: Ptr(""), Status: Ptr("done"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "finished work stays") {
		t.Fatalf("done + снятие спринта: %v", err)
	}
	// Backlog-задача в спринте с явным Backlog
	b := D46Task(t, s, "ждёт", "blocked", next)
	if _, err := s.Update(ctx, b, Patch{Sprint: Ptr("current"), Status: Ptr("backlog"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "Backlog inside a sprint") {
		t.Fatalf("Backlog внутри спринта: %v", err)
	}
	if tk, _ := s.Get(ctx, wip); tk.SprintID == nil || tk.Status != "in_progress" {
		t.Fatalf("отказы изменили задачу: %+v", tk)
	}
}

// S4: процесс без статуса-очереди — правило работу не начинает: статус остаётся.
func TestNoQueueStatusLeavesBacklogR4S4(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	f := DoskaFlow()
	f.Name = "Без очереди"
	f.Statuses[1].Queue = false
	wf, err := s.CreateWorkflow(ctx, f)
	Must(t, err)
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "nq", WorkflowID: wf.ID, Author: "test"})))
	sp := MkSprint(t, s, "nq", "Sprint 1", 0)
	Must(t, ErrOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	id := Mk(t, s, "x", func(n *NewTask) { n.Project = "nq" })
	tk, err := s.Update(ctx, id, Patch{Sprint: Ptr("current"), Author: "test"})
	if err != nil || tk.Status == "in_progress" {
		t.Fatalf("без очереди правило начало работу: %v %+v", err, tk)
	}
}
