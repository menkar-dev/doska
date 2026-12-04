package main

import (
	"context"
	"strings"
	"testing"
)

// Ревью r4, S1: перенос задачи в другой проект спринт не меняет (он общий) и правило
// «спринт ⇔ статус» не запускает — статус остаётся, отказа нет.
func TestProjectMoveSkipsSprintRuleR4S1(t *testing.T) {
	s, cur, _, _ := d46Store(t)
	ctx := context.Background()
	wf, _ := s.WorkflowOf(ctx, "doska")
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "doska2", WorkflowID: wf.ID, Author: "test"})))
	for _, st := range []string{"in_progress", "ready"} {
		id := d46Task(t, s, "t "+st, st, cur)
		tk, err := s.Update(ctx, id, Patch{Project: ptr("doska2"), Author: "test"})
		if err != nil || tk.Status != st || tk.SprintID == nil || tk.Project != "doska2" {
			t.Fatalf("перенос %s: %v %+v", st, err, tk)
		}
	}
}

// S2: удаление запланированного спринта — To Do уходит в Backlog, как при завершении.
func TestDeleteSprintAppliesRuleR4S2(t *testing.T) {
	s, _, next, _ := d46Store(t)
	ctx := context.Background()
	id := d46Task(t, s, "в планируемом", "ready", next)
	must(t, s.DeleteSprint(ctx, next.ID, 1, "test"))
	tk, _ := s.Get(ctx, id)
	if tk.SprintID != nil || tk.Status != "backlog" || !logHas(t, s, id, "Статус: To Do → Backlog") {
		t.Fatalf("после удаления спринта: %+v", tk)
	}
}

// S3: явный статус не обходит замки спринта.
func TestExplicitStatusKeepsSprintLocksR4S3(t *testing.T) {
	s, cur, next, _ := d46Store(t)
	ctx := context.Background()
	wip := d46Task(t, s, "в работе", "in_progress", cur)
	// тот же статус не отключает правило: начатую не вынуть
	if _, err := s.Update(ctx, wip, Patch{Sprint: ptr(""), Status: ptr("in_progress"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "move it to To Do first") {
		t.Fatalf("тот же статус + снятие спринта: %v", err)
	}
	// «закрыть и выйти» из идущего спринта
	if _, err := s.Update(ctx, wip, Patch{Sprint: ptr(""), Status: ptr("done"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "finished work stays") {
		t.Fatalf("done + снятие спринта: %v", err)
	}
	// Backlog-задача в спринте с явным Backlog
	b := d46Task(t, s, "ждёт", "blocked", next)
	if _, err := s.Update(ctx, b, Patch{Sprint: ptr("current"), Status: ptr("backlog"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "Backlog inside a sprint") {
		t.Fatalf("Backlog внутри спринта: %v", err)
	}
	if tk, _ := s.Get(ctx, wip); tk.SprintID == nil || tk.Status != "in_progress" {
		t.Fatalf("отказы изменили задачу: %+v", tk)
	}
}

// S4: процесс без статуса-очереди — правило работу не начинает: статус остаётся.
func TestNoQueueStatusLeavesBacklogR4S4(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	f := doskaFlow()
	f.Name = "Без очереди"
	f.Statuses[1].Queue = false
	wf, err := s.CreateWorkflow(ctx, f)
	must(t, err)
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "nq", WorkflowID: wf.ID, Author: "test"})))
	sp := mkSprint(t, s, "nq", "Sprint 1", 0)
	must(t, errOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	id := mk(t, s, "x", func(n *NewTask) { n.Project = "nq" })
	tk, err := s.Update(ctx, id, Patch{Sprint: ptr("current"), Author: "test"})
	if err != nil || tk.Status == "in_progress" {
		t.Fatalf("без очереди правило начало работу: %v %+v", err, tk)
	}
}
