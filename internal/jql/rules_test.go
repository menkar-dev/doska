package jql

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func statusOf(t *testing.T, st *store.Store, id int64) string {
	t.Helper()
	tk, err := st.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tk.Status
}

type ruleOp struct {
	name string
	run  func(t *testing.T, st *store.Store, ids []int64, ack bool) (warned []int64, err error)
}

func warnedIDs(ws []store.TaskWarnings) []int64 {
	var out []int64
	for _, w := range ws {
		out = append(out, w.ID)
	}
	return out
}

func ruleOps(to string) []ruleOp {
	ctx := context.Background()
	return []ruleOp{
		{"single", func(t *testing.T, st *store.Store, ids []int64, ack bool) ([]int64, error) {
			var warned []int64
			for _, id := range ids {
				tk, err := st.Update(ctx, id, store.Patch{Status: &to, AckWarnings: ack, Author: "test"})
				if err != nil {
					return nil, err
				}
				if len(tk.Warnings) > 0 {
					warned = append(warned, id)
				}
			}
			return warned, nil
		}},
		{"bulk", func(t *testing.T, st *store.Store, ids []int64, ack bool) ([]int64, error) {
			_, err := st.Bulk(ctx, ids, store.Patch{Status: &to, AckWarnings: ack, Author: "test"}, "")
			return nil, err
		}},
		{"bulkedit", func(t *testing.T, st *store.Store, ids []int64, ack bool) ([]int64, error) {
			res, err := st.BulkEdit(ctx, store.BulkInput{IDs: ids, Status: to, AckWarnings: ack, Author: "test"})
			if err != nil {
				return nil, err
			}
			return warnedIDs(res.Warnings), nil
		}},
		{"command", func(t *testing.T, st *store.Store, ids []int64, ack bool) ([]int64, error) {
			res, err := suggester(st).ApplyCommand(ctx, CommandInput{IDs: ids, Command: "state " + to, AckWarnings: ack, Author: "test"}, st.BulkEdit)
			if err != nil {
				return nil, err
			}
			return warnedIDs(res.Warnings), nil
		}},
		{"command-dryrun", func(t *testing.T, st *store.Store, ids []int64, ack bool) ([]int64, error) {
			res, err := suggester(st).ApplyCommand(ctx, CommandInput{IDs: ids, Command: "state " + to, AckWarnings: ack, DryRun: true, Author: "test"}, st.BulkEdit)
			if err != nil {
				return nil, err
			}
			// Пробный прогон ничего не пишет, но предупреждения показывает.
			return warnedIDs(res.Warnings), nil
		}},
	}
}

func planOp(t *testing.T, st *store.Store) ruleOp {
	sp, err := st.CreateSprint(context.Background(), store.SprintInput{Name: store.Ptr("S"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return ruleOp{"plan", func(t *testing.T, st *store.Store, ids []int64, ack bool) ([]int64, error) {
		res, err := st.Plan(context.Background(), sp.ID, store.PlanInput{Add: ids, AckWarnings: ack, Author: "test"})
		if err != nil {
			return nil, err
		}
		return warnedIDs(res.Warnings), nil
	}}
}

// Матрица: список × режим × путь (одиночный, Bulk, BulkEdit, ApplyCommand, пробный прогон, Plan).
// bad — задача без отметок, good — с обязательным пунктом (необязательный не отмечен: он не считается).
func TestTransitionRulesMatrix(t *testing.T) {
	cases := []struct {
		field, label, from, to string
	}{
		{store.FieldDoR, "DoR", "todo", "in_progress"},
		{store.FieldDoD, "DoD", "in_progress", "done"},
	}
	for _, c := range cases {
		for _, mode := range []string{"none", "warn", "block"} {
			ops := ruleOps(c.to)
			if c.field == store.FieldDoR {
				ops = append(ops, ruleOp{name: "plan"}) // подменяется в подтесте: спринт нужен свой
			}
			for i := range ops {
				op := ops[i]
				name := c.label + "/" + mode + "/" + op.name
				t.Run(name, func(t *testing.T) {
					st := store.RuleStore(t)
					if op.name == "plan" {
						op = planOp(t, st)
					}
					store.SetList(t, st, "alpha", c.field, mode, true)
					bad := store.RuleTask(t, st, "alpha", c.from, nil)
					good := store.RuleTask(t, st, "alpha", c.from, map[string][]string{c.field: {"tests"}})
					ids := []int64{bad.ID, good.ID}
					dry := strings.HasSuffix(op.name, "dryrun")
					target := c.to
					if op.name == "plan" {
						target = "ready" // вход в спринт переводит Backlog в To Do
					}
					unchanged := func() {
						t.Helper()
						for _, id := range ids {
							if got := statusOf(t, st, id); got != c.from {
								t.Fatalf("#%d: статус %s, ждали прежний %s", id, got, c.from)
							}
						}
					}
					moved := func(id int64) bool { return statusOf(t, st, id) == target }

					warned, err := op.run(t, st, ids, false)
					switch mode {
					case "none":
						if err != nil || len(warned) != 0 {
							t.Fatalf("none: %v %v", err, warned)
						}
						if dry {
							unchanged()
						} else if !moved(bad.ID) || !moved(good.ID) {
							t.Fatal("none: задачи не сдвинулись")
						}
						return
					case "block":
						if !errors.Is(err, i18n.ErrInvalid) || errors.Is(err, i18n.ErrConflict) || !strings.Contains(err.Error(), "Tests green") {
							t.Fatalf("block: %v", err)
						}
						if strings.Contains(err.Error(), "Docs updated") {
							t.Fatalf("необязательный пункт в отказе: %v", err)
						}
						unchanged()
						if _, err := op.run(t, st, ids, true); !errors.Is(err, i18n.ErrInvalid) {
							t.Fatalf("block с ack_warnings не должен проходить: %v", err)
						}
						unchanged()
						return
					}
					// warn без ack: 409, ничего не меняется (и у «чистой» задачи тоже).
					if !errors.Is(err, i18n.ErrConflict) || !strings.Contains(err.Error(), "Tests green") || !strings.Contains(err.Error(), "ack_warnings") {
						t.Fatalf("warn без ack: %v", err)
					}
					unchanged()
					warned, err = op.run(t, st, ids, true)
					if err != nil {
						t.Fatalf("warn с ack: %v", err)
					}
					if op.name != "bulk" { // Bulk не отдаёт итог пакета
						if len(warned) != 1 || warned[0] != bad.ID {
							t.Fatalf("предупреждения: %v, ждали только #%d", warned, bad.ID)
						}
					}
					if dry {
						unchanged()
						return
					}
					if !moved(bad.ID) || !moved(good.ID) {
						t.Fatal("warn с ack: задачи не сдвинулись")
					}
					if !store.HasEvent(t, st, bad.ID, "Moved with unmet "+c.label+": Tests green") {
						t.Fatal("нет записи «Moved with unmet» в журнале")
					}
					if store.HasEvent(t, st, good.ID, "Moved with unmet") {
						t.Fatal("запись о нарушении у задачи, где всё отмечено")
					}
				})
			}
		}
	}
}

// seedChecklistJQL: в infra включён только DoD (режим none, чтобы сидеть без проверок), в web списков нет.
// x — обязательный пункт отмечен, y — ничего, z — отмечен только необязательный, v — список пуст.
func seedChecklistJQL(t *testing.T, s *store.Store) map[string]int64 {
	t.Helper()
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, store.ProjectInput{Key: "web", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetChecklists(ctx, "infra", map[string]store.ChecklistCfg{store.FieldDoD: {Enabled: true, Mode: "none"}}, "test"); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, c := range []struct {
		key, project string
		tick         []string
	}{{"x", "infra", []string{"tests"}}, {"y", "infra", nil}, {"z", "infra", []string{"docs"}}, {"w", "web", nil}, {"v", "infra", nil}} {
		id := store.Mk(t, s, c.key, func(n *store.NewTask) { n.Project = c.project })
		ids[c.key] = id
		if c.key == "v" {
			continue
		}
		var add []store.ChecklistNew
		for _, it := range store.RuleItems {
			add = append(add, store.ChecklistNew{Text: it.Text, Required: it.Required})
		}
		if c.project == "infra" {
			got, err := s.Update(ctx, id, store.Patch{Fields: map[string]store.ChecklistOps{store.FieldDoD: {Add: add}}, Author: "test"})
			if err != nil {
				t.Fatal(err)
			}
			var check []string
			for i, it := range got.Fields[store.FieldDoD].Items {
				for _, x := range c.tick {
					if store.RuleItems[i].ID == x {
						check = append(check, it.ID)
					}
				}
			}
			if len(check) > 0 {
				if _, err := s.Update(ctx, id, store.Patch{Fields: map[string]store.ChecklistOps{store.FieldDoD: {Check: check}}, Author: "test"}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return ids
}

var checklistJQLCases = []struct{ jql, want string }{
	{`dod = met`, "x v"},
	{`dod = unmet`, "y z"},
	{`dod != met`, "y z w"},
	{`dod != unmet`, "x w v"},
	{`dod IS EMPTY`, "w v"},
	{`dod IS NOT EMPTY`, "x y z"},
	{`dod IN (met, unmet)`, "x y z v"},
	{`dor = met`, ""},
	{`dor = unmet`, ""},
	{`dor IS EMPTY`, "x y z w v"},
	{`dor != met`, "x y z w v"},
	{`dod = met AND project = infra`, "x v"},
	{`NOT dod = met AND project = infra`, "y z"},
}

func titlesOf(t *testing.T, s *store.Store, jql string) string {
	t.Helper()
	res, err := s.Search(context.Background(), store.SearchInput{JQL: jql + " ORDER BY created"})
	if err != nil {
		t.Fatalf("%s: %v", jql, err)
	}
	var out []string
	for _, x := range res.Tasks {
		out = append(out, x.Title)
	}
	return strings.Join(out, " ")
}
