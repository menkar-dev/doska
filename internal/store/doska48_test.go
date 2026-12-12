package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// rowsOf — число строк таблицы: пробный прогон не должен менять ни одну из них.
func asBulk(err error, be **BulkError) bool { return errors.As(err, be) }

func rowsOf(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM `+table).Scan(&n))
	return n
}

func TestPlanDryRunWritesNothing(t *testing.T) {
	s, cur, _, _ := D46Store(t)
	ctx := context.Background()
	a := D46Task(t, s, "Первая", "backlog", nil)
	b := D46Task(t, s, "Вторая", "backlog", nil)
	var tables []string
	listTables := `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`
	if testBackendPG {
		listTables = `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`
	}
	rows, err := s.DB.Query(listTables)
	Must(t, err)
	for rows.Next() {
		var n string
		Must(t, rows.Scan(&n))
		tables = append(tables, n)
	}
	rows.Close()
	snap := map[string]int{}
	for _, n := range tables {
		snap[n] = rowsOf(t, s, n)
	}
	res, err := s.Plan(ctx, cur.ID, PlanInput{Add: []int64{a, b}, DryRun: true, Author: "test"})
	Must(t, err)
	if !res.DryRun || res.After.Points != cur.Points+6 || res.Sprint.Points != cur.Points || res.Count != 2 {
		t.Fatalf("итоги пробного прогона: %+v / %+v", res.Sprint, res.After)
	}
	for _, n := range tables {
		if got := rowsOf(t, s, n); got != snap[n] {
			t.Errorf("пробный прогон изменил %s: %d -> %d", n, snap[n], got)
		}
	}
	if tk, _ := s.Get(ctx, a); tk.SprintID != nil || tk.Category != "backlog" {
		t.Fatalf("задача изменилась: %+v", tk)
	}
}

func TestPlanAddRemoveAndAllOrNothing(t *testing.T) {
	s, cur, _, _ := D46Store(t)
	ctx := context.Background()
	a := D46Task(t, s, "Первая", "backlog", nil)
	b := D46Task(t, s, "Вторая", "backlog", nil)
	started := D46Task(t, s, "Начатая", "in_progress", cur)
	todo := D46Task(t, s, "Готовая к работе", "ready", cur)
	// Одна начатая в remove — не меняется ни одна, в failures именно она.
	_, err := s.Plan(ctx, cur.ID, PlanInput{Add: []int64{a}, Remove: []int64{started, todo}, Author: "test"})
	var be *BulkError
	if err == nil || !asBulk(err, &be) || len(be.Failures) != 1 || be.Failures[0].ID != started ||
		!strings.Contains(be.Failures[0].Error, "To Do first") {
		t.Fatalf("ждали отказ по начатой: %v", err)
	}
	if tk, _ := s.Get(ctx, a); tk.SprintID != nil {
		t.Fatal("a ушла в спринт при отказе пакета")
	}
	if tk, _ := s.Get(ctx, todo); tk.SprintID == nil {
		t.Fatal("todo вышла из спринта при отказе пакета")
	}
	// Задача не из этого спринта в remove — отказ.
	if _, err := s.Plan(ctx, cur.ID, PlanInput{Remove: []int64{b}, Author: "test"}); err == nil || !asBulk(err, &be) {
		t.Fatalf("ждали отказ: %v", err)
	}
	// Успех: добавить две, вынуть одну; статусы по правилу.
	res, err := s.Plan(ctx, cur.ID, PlanInput{Add: []int64{a, b}, Remove: []int64{todo}, Author: "test"})
	Must(t, err)
	// +3 +3 за две добавленные и -3 за вынутую.
	if res.Count != 3 || res.After.Points != res.Sprint.Points+3 {
		t.Fatalf("итоги: до %+v, после %+v", res.Sprint, res.After)
	}
	ta, _ := s.Get(ctx, a)
	if ta.SprintID == nil || ta.Status != "ready" {
		t.Fatalf("a: %+v", ta)
	}
	tt, _ := s.Get(ctx, todo)
	if tt.SprintID != nil || tt.Category != "backlog" {
		t.Fatalf("todo: %+v", tt)
	}
	if _, err := s.Plan(ctx, cur.ID, PlanInput{Add: []int64{a}, Remove: []int64{a}, Author: "test"}); err == nil {
		t.Fatal("add и remove одной задачи — отказ")
	}
	// if_updated_at: устаревшее значение даёт 409-отказ задачи.
	if _, err := s.Plan(ctx, cur.ID, PlanInput{Remove: []int64{a}, Author: "test",
		IfUpdatedAt: map[string]string{Itoa(a): "2000-01-01T00:00:00Z"}}); err == nil {
		t.Fatal("устаревший if_updated_at должен отказать")
	}
}
