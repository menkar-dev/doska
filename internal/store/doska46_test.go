package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func TestSprintStatusRule(t *testing.T) {
	s, cur, next, _ := D46Store(t)
	ctx := context.Background()

	// Бэклог → спринт: To Do, одна запись и одно уведомление.
	id := Mk(t, s, "a", func(n *NewTask) { n.Project = "doska"; n.Assignee = "claude-b" })
	logs := len(detailLog(t, s, id))
	unread, _ := s.Unread(ctx, "claude-b")
	tk, err := s.Update(ctx, id, Patch{Sprint: Ptr("current"), Author: "claude-a"})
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
		x := D46Task(t, s, st, st, cur)
		tk, err := s.Update(ctx, x, Patch{Sprint: Ptr("backlog"), Author: "test"})
		if err != nil || tk.Status != "backlog" || tk.SprintID != nil {
			t.Fatalf("%s из спринта: %v %+v", st, err, tk)
		}
	}
	// Начатую — нет: «move it to To Do first», и ничего не меняется.
	for _, st := range []string{"in_progress", "review"} {
		x := D46Task(t, s, st, st, cur)
		_, err := s.Update(ctx, x, Patch{Sprint: Ptr(""), Author: "test"})
		if !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "move it to To Do first") {
			t.Fatalf("%s из спринта: %v", st, err)
		}
		if tk, _ := s.Get(ctx, x); tk.Status != st || tk.SprintID == nil {
			t.Fatalf("%s после отказа: %+v", st, tk)
		}
	}
	// Сделанную — из идущего спринта не вынуть и не перенести.
	done := D46Task(t, s, "done", "done", cur)
	for _, to := range []string{"", "next"} {
		if _, err := s.Update(ctx, done, Patch{Sprint: Ptr(to), Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
			t.Fatalf("done → %q: %v", to, err)
		}
	}
	// Начатая между спринтами переезжает, статус тот же.
	wip := D46Task(t, s, "wip", "in_progress", cur)
	if tk, err := s.Update(ctx, wip, Patch{Sprint: Ptr("next"), Author: "test"}); err != nil || tk.Status != "in_progress" || *tk.SprintID != next.ID {
		t.Fatalf("next: %v %+v", err, tk)
	}
	// Явный статус вместе со спринтом — как задан.
	y := D46Task(t, s, "y", "in_progress", cur)
	if tk, err := s.Update(ctx, y, Patch{Sprint: Ptr(""), Status: Ptr("ready"), Author: "test"}); err != nil || tk.Status != "ready" || tk.SprintID != nil {
		t.Fatalf("явный статус: %v %+v", err, tk)
	}
	// Создание сразу в спринте — To Do.
	c, err := s.Create(ctx, NewTask{Title: "c", Project: "doska", Sprint: "current", Author: "test"})
	if err != nil || c.Status != "ready" {
		t.Fatalf("создание в спринте: %v %+v", err, c)
	}
}

func TestSprintKeywords(t *testing.T) {
	s, cur, next, later := D46Store(t)
	ctx := context.Background()
	for ref, want := range map[string]int64{"current": cur.ID, "active": cur.ID, "next": next.ID, "Sprint 6": later.ID} {
		id := D46Task(t, s, ref, "backlog", nil)
		tk, err := s.Update(ctx, id, Patch{Sprint: Ptr(ref), Author: "test"})
		if err != nil || tk.SprintID == nil || *tk.SprintID != want {
			t.Fatalf("%s: %v %+v", ref, err, tk)
		}
	}
	// Ни одного запланированного: next — отметка «следующий спринт».
	for _, sp := range []*Sprint{next, later} {
		Must(t, s.DeleteSprint(ctx, sp.ID, 1, "test"))
	}
	id := D46Task(t, s, "z", "backlog", nil)
	if tk, err := s.Update(ctx, id, Patch{Sprint: Ptr("next"), Author: "test"}); err != nil || tk.SprintID != nil || !tk.NextSprint {
		t.Fatalf("next без запланированных: %v", err)
	}
	// Закрытый — по-прежнему отказ.
	Must(t, ErrOnly(s.CompleteSprint(ctx, cur.ID, CompleteInput{MoveTo: "backlog", Author: "test"})))
	if _, err := s.Update(ctx, id, Patch{Sprint: Ptr(Itoa(cur.ID)), Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("закрытый: %v", err)
	}
	if _, err := s.Update(ctx, id, Patch{Sprint: Ptr("current"), Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("current без идущего: %v", err)
	}
}

func TestBulkSprintAllOrNothingAndDryRun(t *testing.T) {
	s, cur, next, _ := D46Store(t)
	ctx := context.Background()
	a := D46Task(t, s, "a", "backlog", nil)
	b := D46Task(t, s, "b", "backlog", nil)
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
	SetStatus(t, s, b, "in_progress")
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
	Must(t, err)
	return d.Log
}

// База, где №40 уже занят запусками агентов (launch-agents), получает столбец отметки шагом №41.
func TestNextSprintAfterAgentRuns(t *testing.T) {
	SkipPG(t, "user_version и файл — только SQLite")
	path := t.TempDir() + "/runs.db"
	s, err := OpenStore(path, 0)
	Must(t, err)
	MustExec(t, s.DB, `ALTER TABLE tasks DROP COLUMN next_sprint`)
	MustExec(t, s.DB, `PRAGMA user_version = 40`)
	Must(t, s.DB.Close())
	s, err = OpenStore(path, 0)
	Must(t, err)
	defer s.DB.Close()
	var n int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'next_sprint'`).Scan(&n))
	if n != 1 {
		t.Fatal("столбца next_sprint нет")
	}
}
