package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// doskaFlow — процесс как у «Doska»: To Do — первый статус категории active,
// в бэклог возвращаются только из To Do, Blocked и Waiting for Owner.
func doskaFlow() WorkflowInput {
	return WorkflowInput{
		Name: "Doska test",
		Statuses: []WStatus{
			{Key: "backlog", Label: "Backlog", Category: "backlog"},
			{Key: "ready", Label: "To Do", Category: "active", Queue: true},
			{Key: "in_progress", Label: "In Progress", Category: "active"},
			{Key: "review", Label: "Code Review", Category: "active"},
			{Key: "blocked", Label: "Blocked", Category: "waiting"},
			{Key: "waiting_owner", Label: "Waiting for Owner", Category: "waiting", WaitsOwner: true},
			{Key: "done", Label: "Done", Category: "done"},
			{Key: "cancelled", Label: "Won't Do", Category: "cancelled"},
		},
		Transitions: []Transition{
			{"backlog", "ready"}, {"ready", "backlog"}, {"ready", "in_progress"}, {"in_progress", "ready"},
			{"in_progress", "review"}, {"review", "in_progress"}, {"review", "done"}, {"in_progress", "done"},
			{"in_progress", "blocked"}, {"blocked", "in_progress"}, {"blocked", "backlog"}, {"ready", "blocked"},
			{"ready", "waiting_owner"}, {"waiting_owner", "ready"}, {"waiting_owner", "backlog"},
			{"backlog", "cancelled"}, {"ready", "cancelled"},
		},
		Author: "test",
	}
}

// d46Store — проект doska на процессе doskaFlow, идущий спринт «Sprint 4» и
// запланированные «Sprint 6» (позже) и «Sprint 5» (раньше).
func d46Store(t *testing.T) (*Store, *Sprint, *Sprint, *Sprint) {
	t.Helper()
	s := newTestStore(t)
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, doskaFlow())
	must(t, err)
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "doska", WorkflowID: wf.ID, Author: "test"})))
	cur := mkSprint(t, s, "doska", "Sprint 4", 20)
	must(t, errOnly(s.StartSprint(ctx, cur.ID, SprintInput{Author: "test"})))
	later, err := s.CreateSprint(ctx, "doska", SprintInput{Name: ptr("Sprint 6"), StartDate: ptr("2027-01-10"), Author: "test"})
	must(t, err)
	next, err := s.CreateSprint(ctx, "doska", SprintInput{Name: ptr("Sprint 5"), StartDate: ptr("2026-12-20"), Author: "test"})
	must(t, err)
	return s, cur, next, later
}

func d46Task(t *testing.T, s *Store, title, status string, sprint *Sprint) int64 {
	t.Helper()
	id := mk(t, s, title, func(n *NewTask) { n.Project = "doska"; n.Points = ptrInt(3) })
	if sprint != nil {
		must(t, errOnly(s.Update(context.Background(), id, Patch{Sprint: ptr(itoa(sprint.ID)), Author: "test"})))
	}
	for _, st := range map[string][]string{
		"backlog": nil, "ready": nil,
		"in_progress": {"in_progress"}, "review": {"in_progress", "review"},
		"blocked": {"blocked"}, "waiting_owner": {"waiting_owner"}, "done": {"in_progress", "done"},
	}[status] {
		setStatus(t, s, id, st)
	}
	return id
}

func TestSprintStatusRule(t *testing.T) {
	s, cur, next, _ := d46Store(t)
	ctx := context.Background()

	// Бэклог → спринт: To Do, одна запись и одно уведомление.
	id := mk(t, s, "a", func(n *NewTask) { n.Project = "doska"; n.Assignee = "claude-b" })
	logs := len(detailLog(t, s, id))
	unread, _ := s.Unread(ctx, "claude-b")
	tk, err := s.Update(ctx, id, Patch{Sprint: ptr("current"), Author: "claude-a"})
	if err != nil || tk.Status != "ready" || tk.SprintID == nil || *tk.SprintID != cur.ID {
		t.Fatalf("в спринт: %v %+v", err, tk)
	}
	lg := detailLog(t, s, id)
	if last := lg[len(lg)-1]; len(lg) != logs+1 || !strings.Contains(last.Text, "Sprint 4") || !strings.Contains(last.Text, "Backlog → To Do") {
		t.Fatalf("история: %d→%d %+v", logs, len(lg), lg)
	}
	if u, _ := s.Unread(ctx, "claude-b"); u != unread+1 {
		t.Fatalf("уведомлений %d → %d, нужно одно", unread, u)
	}

	// Снять спринт: To Do, Blocked, Waiting for Owner — в Backlog.
	for _, st := range []string{"ready", "blocked", "waiting_owner"} {
		x := d46Task(t, s, st, st, cur)
		tk, err := s.Update(ctx, x, Patch{Sprint: ptr("backlog"), Author: "test"})
		if err != nil || tk.Status != "backlog" || tk.SprintID != nil {
			t.Fatalf("%s из спринта: %v %+v", st, err, tk)
		}
	}
	// Начатую — нет: «move it to To Do first», и ничего не меняется.
	for _, st := range []string{"in_progress", "review"} {
		x := d46Task(t, s, st, st, cur)
		_, err := s.Update(ctx, x, Patch{Sprint: ptr(""), Author: "test"})
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "move it to To Do first") {
			t.Fatalf("%s из спринта: %v", st, err)
		}
		if tk, _ := s.Get(ctx, x); tk.Status != st || tk.SprintID == nil {
			t.Fatalf("%s после отказа: %+v", st, tk)
		}
	}
	// Сделанную — из идущего спринта не вынуть и не перенести.
	done := d46Task(t, s, "done", "done", cur)
	for _, to := range []string{"", "next"} {
		if _, err := s.Update(ctx, done, Patch{Sprint: ptr(to), Author: "test"}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("done → %q: %v", to, err)
		}
	}
	// Начатая между спринтами переезжает, статус тот же.
	wip := d46Task(t, s, "wip", "in_progress", cur)
	if tk, err := s.Update(ctx, wip, Patch{Sprint: ptr("next"), Author: "test"}); err != nil || tk.Status != "in_progress" || *tk.SprintID != next.ID {
		t.Fatalf("next: %v %+v", err, tk)
	}
	// Явный статус вместе со спринтом — как задан.
	y := d46Task(t, s, "y", "in_progress", cur)
	if tk, err := s.Update(ctx, y, Patch{Sprint: ptr(""), Status: ptr("ready"), Author: "test"}); err != nil || tk.Status != "ready" || tk.SprintID != nil {
		t.Fatalf("явный статус: %v %+v", err, tk)
	}
	// Создание сразу в спринте — To Do.
	c, err := s.Create(ctx, NewTask{Title: "c", Project: "doska", Sprint: "current", Author: "test"})
	if err != nil || c.Status != "ready" {
		t.Fatalf("создание в спринте: %v %+v", err, c)
	}
}

func TestSprintKeywords(t *testing.T) {
	s, cur, next, later := d46Store(t)
	ctx := context.Background()
	for ref, want := range map[string]int64{"current": cur.ID, "active": cur.ID, "next": next.ID, "Sprint 6": later.ID} {
		id := d46Task(t, s, ref, "backlog", nil)
		tk, err := s.Update(ctx, id, Patch{Sprint: ptr(ref), Author: "test"})
		if err != nil || tk.SprintID == nil || *tk.SprintID != want {
			t.Fatalf("%s: %v %+v", ref, err, tk)
		}
	}
	// Ни одного запланированного: next — 400 со списком открытых.
	for _, sp := range []*Sprint{next, later} {
		must(t, s.DeleteSprint(ctx, sp.ID, 1, "test"))
	}
	id := d46Task(t, s, "z", "backlog", nil)
	if _, err := s.Update(ctx, id, Patch{Sprint: ptr("next"), Author: "test"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Sprint 4") {
		t.Fatalf("next без запланированных: %v", err)
	}
	// Закрытый — по-прежнему отказ.
	must(t, errOnly(s.CompleteSprint(ctx, cur.ID, CompleteInput{MoveTo: "backlog", Author: "test"})))
	if _, err := s.Update(ctx, id, Patch{Sprint: ptr(itoa(cur.ID)), Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("закрытый: %v", err)
	}
	if _, err := s.Update(ctx, id, Patch{Sprint: ptr("current"), Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("current без идущего: %v", err)
	}
}

func TestBulkSprintAllOrNothingAndDryRun(t *testing.T) {
	s, cur, next, _ := d46Store(t)
	ctx := context.Background()
	a := d46Task(t, s, "a", "backlog", nil)
	b := d46Task(t, s, "b", "backlog", nil)
	logs := len(detailLog(t, s, a))

	// Пробный прогон: ответ «после», в базе ничего.
	res, err := s.BulkEdit(ctx, BulkInput{IDs: []int64{a, b}, Sprint: "current", DryRun: true, Author: "test"})
	if err != nil || !res.DryRun || res.Count != 2 || res.Tasks[0].Status != "ready" || len(res.Sprints) != 1 {
		t.Fatalf("dry_run: %v %+v", err, res)
	}
	d := res.Sprints[0]
	if d.ID != cur.ID || d.Before != 0 || d.After != 6 || d.Capacity == nil || *d.Capacity != 20 {
		t.Fatalf("итог спринта: %+v", d)
	}
	for _, x := range []int64{a, b} {
		if tk, _ := s.Get(ctx, x); tk.Status != "backlog" || tk.SprintID != nil {
			t.Fatalf("dry_run записал: %+v", tk)
		}
	}
	if len(detailLog(t, s, a)) != logs {
		t.Fatal("dry_run оставил историю")
	}
	// По-настоящему.
	if res, err = s.BulkEdit(ctx, BulkInput{IDs: []int64{a, b}, Sprint: "current", Author: "test"}); err != nil || res.DryRun || res.Tasks[1].Status != "ready" {
		t.Fatalf("bulk: %v %+v", err, res)
	}
	// Всё или ничего: начатую не вынуть — не вынимается ни одна.
	setStatus(t, s, b, "in_progress")
	var be *BulkError
	_, err = s.BulkEdit(ctx, BulkInput{IDs: []int64{a, b}, Sprint: "backlog", Author: "test"})
	if !errors.As(err, &be) || len(be.Failures) != 1 || be.Failures[0].ID != b || !strings.Contains(be.Failures[0].Error, "move it to To Do first") {
		t.Fatalf("всё или ничего: %v", err)
	}
	if tk, _ := s.Get(ctx, a); tk.Status != "ready" || tk.SprintID == nil {
		t.Fatalf("a изменилась при отказе пакета: %+v", tk)
	}
	// dry_run с отказом — тот же 400.
	if _, err := s.BulkEdit(ctx, BulkInput{IDs: []int64{a, b}, Sprint: "backlog", DryRun: true, Author: "test"}); !errors.As(err, &be) {
		t.Fatalf("dry_run с отказом: %v", err)
	}
	// Перенос в next: два спринта в итоге, velocity без закрытых — 0.
	res, err = s.BulkEdit(ctx, BulkInput{IDs: []int64{a, b}, Sprint: "next", DryRun: true, Author: "test"})
	if err != nil || len(res.Sprints) != 2 || res.Sprints[0].After != 0 || res.Sprints[1].ID != next.ID || res.Sprints[1].After != 6 {
		t.Fatalf("перенос: %v %+v", err, res)
	}
}

func detailLog(t *testing.T, s *Store, id int64) []Entry {
	t.Helper()
	d, err := s.Detail(context.Background(), id)
	must(t, err)
	return d.Log
}
