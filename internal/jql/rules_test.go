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

// bad has no ticks, good has the required item ticked (the optional one does not count).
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
				ops = append(ops, ruleOp{name: "plan"}) // needs a sprint of its own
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
						target = "ready" // entering a sprint moves Backlog to To Do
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
					// the clean issue too
					if !errors.Is(err, i18n.ErrConflict) || !strings.Contains(err.Error(), "Tests green") || !strings.Contains(err.Error(), "ack_warnings") {
						t.Fatalf("warn без ack: %v", err)
					}
					unchanged()
					warned, err = op.run(t, st, ids, true)
					if err != nil {
						t.Fatalf("warn с ack: %v", err)
					}
					if op.name != "bulk" { // Bulk does not return the batch result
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
