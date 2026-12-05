package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var ruleItems = []ChecklistItem{
	{ID: "tests", Text: "Tests green", Required: true},
	{ID: "docs", Text: "Docs updated"},
}

func ruleStore(t *testing.T) *Store {
	t.Helper()
	st, err := openMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, k := range []string{"alpha", "beta"} {
		if _, err := st.CreateProject(context.Background(), ProjectInput{Key: k, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func setList(t *testing.T, st *Store, project, field, mode string, enabled bool) {
	t.Helper()
	cfg := ChecklistCfg{Enabled: enabled, Mode: mode, Items: ruleItems}
	if _, err := st.SetChecklists(context.Background(), project, map[string]ChecklistCfg{field: cfg}, "test"); err != nil {
		t.Fatal(err)
	}
}

func ruleTask(t *testing.T, st *Store, project, status string, tick map[string][]string) *Task {
	t.Helper()
	ctx := context.Background()
	tk, err := st.Create(ctx, NewTask{Title: "T", Project: project, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if status != "todo" {
		if _, err := st.Update(ctx, tk.ID, Patch{Status: &status, AckWarnings: true, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(tick) > 0 {
		ops := map[string]ChecklistOps{}
		for f, ids := range tick {
			ops[f] = ChecklistOps{Check: ids}
		}
		if _, err := st.Update(ctx, tk.ID, Patch{Fields: ops, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	return tk
}

func statusOf(t *testing.T, st *Store, id int64) string {
	t.Helper()
	tk, err := st.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tk.Status
}

type ruleOp struct {
	name string
	run  func(t *testing.T, st *Store, ids []int64, ack bool) (warned []int64, err error)
}

func warnedIDs(ws []TaskWarnings) []int64 {
	var out []int64
	for _, w := range ws {
		out = append(out, w.ID)
	}
	return out
}

func ruleOps(to string) []ruleOp {
	ctx := context.Background()
	return []ruleOp{
		{"single", func(t *testing.T, st *Store, ids []int64, ack bool) ([]int64, error) {
			var warned []int64
			for _, id := range ids {
				tk, err := st.Update(ctx, id, Patch{Status: &to, AckWarnings: ack, Author: "test"})
				if err != nil {
					return nil, err
				}
				if len(tk.Warnings) > 0 {
					warned = append(warned, id)
				}
			}
			return warned, nil
		}},
		{"bulk", func(t *testing.T, st *Store, ids []int64, ack bool) ([]int64, error) {
			_, err := st.Bulk(ctx, ids, Patch{Status: &to, AckWarnings: ack, Author: "test"}, "")
			return nil, err
		}},
		{"bulkedit", func(t *testing.T, st *Store, ids []int64, ack bool) ([]int64, error) {
			res, err := st.BulkEdit(ctx, BulkInput{IDs: ids, Status: to, AckWarnings: ack, Author: "test"})
			if err != nil {
				return nil, err
			}
			return warnedIDs(res.Warnings), nil
		}},
		{"command", func(t *testing.T, st *Store, ids []int64, ack bool) ([]int64, error) {
			res, err := st.ApplyCommand(ctx, CommandInput{IDs: ids, Command: "state " + to, AckWarnings: ack, Author: "test"})
			if err != nil {
				return nil, err
			}
			return warnedIDs(res.Warnings), nil
		}},
		{"command-dryrun", func(t *testing.T, st *Store, ids []int64, ack bool) ([]int64, error) {
			res, err := st.ApplyCommand(ctx, CommandInput{IDs: ids, Command: "state " + to, AckWarnings: ack, DryRun: true, Author: "test"})
			if err != nil {
				return nil, err
			}
			// Пробный прогон ничего не пишет, но предупреждения показывает.
			return warnedIDs(res.Warnings), nil
		}},
	}
}

func planOp(t *testing.T, st *Store) ruleOp {
	sp, err := st.CreateSprint(context.Background(), SprintInput{Name: ptr("S"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return ruleOp{"plan", func(t *testing.T, st *Store, ids []int64, ack bool) ([]int64, error) {
		res, err := st.Plan(context.Background(), sp.ID, PlanInput{Add: ids, AckWarnings: ack, Author: "test"})
		if err != nil {
			return nil, err
		}
		return warnedIDs(res.Warnings), nil
	}}
}

func hasEvent(t *testing.T, st *Store, id int64, sub string) bool {
	t.Helper()
	return logHas(t, st, id, sub)
}

// Матрица: список × режим × путь (одиночный, Bulk, BulkEdit, ApplyCommand, пробный прогон, Plan).
// bad — задача без отметок, good — с обязательным пунктом (необязательный не отмечен: он не считается).
func TestTransitionRulesMatrix(t *testing.T) {
	cases := []struct {
		field, label, from, to string
	}{
		{fieldDoR, "DoR", "todo", "in_progress"},
		{fieldDoD, "DoD", "in_progress", "done"},
	}
	for _, c := range cases {
		for _, mode := range []string{"none", "warn", "block"} {
			ops := ruleOps(c.to)
			if c.field == fieldDoR {
				ops = append(ops, ruleOp{name: "plan"}) // подменяется в подтесте: спринт нужен свой
			}
			for i := range ops {
				op := ops[i]
				name := c.label + "/" + mode + "/" + op.name
				t.Run(name, func(t *testing.T) {
					st := ruleStore(t)
					if op.name == "plan" {
						op = planOp(t, st)
					}
					setList(t, st, "alpha", c.field, mode, true)
					bad := ruleTask(t, st, "alpha", c.from, nil)
					good := ruleTask(t, st, "alpha", c.from, map[string][]string{c.field: {"tests"}})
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
						if !errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "Tests green") {
							t.Fatalf("block: %v", err)
						}
						if strings.Contains(err.Error(), "Docs updated") {
							t.Fatalf("необязательный пункт в отказе: %v", err)
						}
						unchanged()
						if _, err := op.run(t, st, ids, true); !errors.Is(err, ErrInvalid) {
							t.Fatalf("block с ack_warnings не должен проходить: %v", err)
						}
						unchanged()
						return
					}
					// warn без ack: 409, ничего не меняется (и у «чистой» задачи тоже).
					if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "Tests green") || !strings.Contains(err.Error(), "ack_warnings") {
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
					if !hasEvent(t, st, bad.ID, "Moved with unmet "+c.label+": Tests green") {
						t.Fatal("нет записи «Moved with unmet» в журнале")
					}
					if hasEvent(t, st, good.ID, "Moved with unmet") {
						t.Fatal("запись о нарушении у задачи, где всё отмечено")
					}
				})
			}
		}
	}
}

// Оба списка выключены или в режиме none: ничего не проверяется и в ответах нет warnings.
func TestTransitionRulesOffChangesNothing(t *testing.T) {
	st := ruleStore(t)
	ctx := context.Background()
	setList(t, st, "beta", fieldDoR, "none", true)
	setList(t, st, "beta", fieldDoD, "block", false)
	for _, p := range []string{"alpha", "beta"} {
		tk := ruleTask(t, st, p, "todo", nil)
		for _, to := range []string{"in_progress", "done"} {
			got, err := st.Update(ctx, tk.ID, Patch{Status: &to, Author: "test"})
			if err != nil {
				t.Fatalf("%s → %s: %v", p, to, err)
			}
			if len(got.Warnings) != 0 {
				t.Fatalf("%s: warnings %v", p, got.Warnings)
			}
			b, _ := json.Marshal(got)
			if strings.Contains(string(b), "warnings") {
				t.Fatalf("%s: warnings в JSON: %s", p, b)
			}
		}
		for _, id := range []int64{tk.ID} {
			if hasEvent(t, st, id, "Moved with unmet") {
				t.Fatal("запись о нарушении при выключенных списках")
			}
		}
	}
	res, err := st.BulkEdit(ctx, BulkInput{IDs: []int64{ruleTask(t, st, "beta", "todo", nil).ID}, Status: "in_progress", Author: "test"})
	if err != nil || len(res.Warnings) != 0 {
		t.Fatalf("bulk: %v %v", err, res)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "warnings") {
		t.Fatalf("warnings в JSON пакета: %s", b)
	}
}

// DoR warn и DoD block в одном проекте; отметки того же запроса учитываются; cancelled, внутри категории,
// перенос в другой проект.
func TestTransitionRulesMixedAndEdges(t *testing.T) {
	st := ruleStore(t)
	ctx := context.Background()
	setList(t, st, "alpha", fieldDoR, "warn", true)
	setList(t, st, "alpha", fieldDoD, "block", true)
	st2 := func(s string) *string { return &s }

	a := ruleTask(t, st, "alpha", "todo", nil)
	if _, err := st.Update(ctx, a.ID, Patch{Status: st2("in_progress")}); !errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalid) {
		t.Fatalf("DoR warn: %v", err)
	}
	if _, err := st.Update(ctx, a.ID, Patch{Status: st2("in_progress"), AckWarnings: true}); err != nil {
		t.Fatal(err)
	}
	// Внутри категории active DoD не проверяется.
	if _, err := st.Update(ctx, a.ID, Patch{Status: st2("qa")}); err != nil {
		t.Fatalf("active → active: %v", err)
	}
	if _, err := st.Update(ctx, a.ID, Patch{Status: st2("done")}); !errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) {
		t.Fatalf("DoD block: %v", err)
	}
	// Отметка и закрытие одним запросом.
	got, err := st.Update(ctx, a.ID, Patch{Status: st2("done"), Fields: map[string]ChecklistOps{fieldDoD: {Check: []string{"tests"}}}, Author: "test"})
	if err != nil || got.Status != "done" || len(got.Warnings) != 0 {
		t.Fatalf("отметить и закрыть: %v %+v", err, got)
	}
	// Отмена не проверяется ни одним из списков.
	c := ruleTask(t, st, "alpha", "todo", nil)
	if _, err := st.Update(ctx, c.ID, Patch{Status: st2("cancelled")}); err != nil {
		t.Fatalf("cancelled из Backlog: %v", err)
	}
	d := ruleTask(t, st, "alpha", "in_progress", nil)
	if _, err := st.Update(ctx, d.ID, Patch{Status: st2("cancelled")}); err != nil {
		t.Fatalf("cancelled из работы: %v", err)
	}
	// Перенос в другой проект: действуют настройки проекта-цели.
	e := ruleTask(t, st, "beta", "in_progress", nil)
	if _, err := st.Update(ctx, e.ID, Patch{Status: st2("done")}); err != nil {
		t.Fatalf("beta без списков: %v", err)
	}
	f := ruleTask(t, st, "beta", "in_progress", nil)
	if _, err := st.Update(ctx, f.ID, Patch{Project: st2("alpha"), Status: st2("done")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("перенос в alpha с закрытием: %v", err)
	}
	g := ruleTask(t, st, "alpha", "in_progress", nil)
	if _, err := st.Update(ctx, g.ID, Patch{Project: st2("beta"), Status: st2("done")}); err != nil {
		t.Fatalf("перенос в beta с закрытием: %v", err)
	}
}

// Только DoD включён: выход из Backlog не проверяется, закрытие — да. Только DoR — зеркально. Через REST и MCP.
func TestTransitionRulesOnlyOneListRESTandMCP(t *testing.T) {
	for _, c := range []struct{ on, off, first, last string }{
		{"cf_dod", "cf_dor", "in_progress", "done"},
		{"cf_dor", "cf_dod", "in_progress", "done"},
	} {
		t.Run(c.on, func(t *testing.T) {
			_, srv := checklistBoard(t)
			call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{
				c.on: map[string]any{"enabled": true, "mode": "block", "items": dodItems}}, 200)
			tool := func(name string, args map[string]any) (string, bool) {
				return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
			}
			patch := func(id int64, status string, code int) string {
				return string(call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"status": status}, code))
			}
			for _, via := range []string{"rest", "mcp"} {
				id := newTaskIn(t, srv, "alpha")
				move := func(status string, ok bool) {
					t.Helper()
					if via == "rest" {
						code := 200
						if !ok {
							code = 400
						}
						body := patch(id, status, code)
						if !ok && !strings.Contains(body, "Tests green") {
							t.Fatalf("отказ без пунктов: %s", body)
						}
						return
					}
					txt, bad := tool("update_task", map[string]any{"id": id, "author": "claude-dev", "status": status})
					if bad == ok || (!ok && !strings.Contains(txt, "Tests green")) {
						t.Fatalf("mcp %s: bad=%v %s", status, bad, txt)
					}
				}
				if c.on == "cf_dod" {
					move("in_progress", true) // выход из Backlog не проверяется
					move("done", false)
				} else {
					move("in_progress", false) // DoR блокирует выход из Backlog
					call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"check": []string{"tests"}}}}, 200)
					move("in_progress", true)
					move("done", true) // DoD выключен: закрытие не проверяется
				}
			}
		})
	}
}

// REST: warn даёт 409 с warnings, с ack_warnings — 200 и warnings в ответе; пакет и план — failures с warnings.
func TestTransitionRulesWarnREST(t *testing.T) {
	st, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{
		"cf_dod": map[string]any{"enabled": true, "mode": "warn", "items": dodItems}}, 200)
	id := newTaskIn(t, srv, "alpha")
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"status": "in_progress"}, 200)

	var e struct {
		Warnings []string `json:"warnings"`
	}
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"status": "done"}, 409), &e)
	if len(e.Warnings) != 1 || !strings.Contains(e.Warnings[0], "Tests green") {
		t.Fatalf("409: %+v", e)
	}
	var bulk struct {
		Failures []BulkFailure `json:"failures"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{id}, "status": "done"}, 409), &bulk)
	if len(bulk.Failures) != 1 || len(bulk.Failures[0].Warnings) != 1 {
		t.Fatalf("bulk 409: %+v", bulk)
	}
	json.Unmarshal(call(t, srv, "POST", "/api/command", map[string]any{"ids": []int64{id}, "command": "state done"}, 409), &bulk)
	if len(bulk.Failures) != 1 {
		t.Fatalf("command 409: %+v", bulk)
	}
	var got Task
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"status": "done", "ack_warnings": true}, 200), &got)
	if got.Status != "done" || len(got.Warnings) != 1 {
		t.Fatalf("200 с ack: %+v", got)
	}
	if !logHas(t, st, id, "Moved with unmet DoD: Tests green") {
		t.Fatal("нет записи в журнале")
	}
	// Пакет с ack: warnings в итоге.
	id2 := newTaskIn(t, srv, "alpha")
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id2), map[string]any{"status": "in_progress"}, 200)
	var br BulkResult
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{id2}, "status": "done", "ack_warnings": true}, 200), &br)
	if len(br.Warnings) != 1 || br.Warnings[0].ID != id2 {
		t.Fatalf("bulk с ack: %+v", br)
	}
	// MCP: ack_warnings в update_task, bulk_update, apply_command.
	tool := func(name string, args map[string]any) (string, bool) {
		return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
	}
	id3 := newTaskIn(t, srv, "alpha")
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id3), map[string]any{"status": "in_progress"}, 200)
	if txt, bad := tool("update_task", map[string]any{"id": id3, "author": "claude-dev", "status": "done"}); !bad || !strings.Contains(txt, "ack_warnings") {
		t.Fatalf("mcp без ack: %v %s", bad, txt)
	}
	if txt, bad := tool("bulk_update", map[string]any{"ids": []int64{id3}, "author": "claude-dev", "status": "done", "ack_warnings": true, "dry_run": true}); bad || !strings.Contains(txt, `"warnings"`) {
		t.Fatalf("mcp bulk dry run с ack: %v %s", bad, txt)
	}
	if txt, bad := tool("apply_command", map[string]any{"ids": []int64{id3}, "author": "claude-dev", "command": "state done", "ack_warnings": true}); bad || !strings.Contains(txt, `"warnings"`) {
		t.Fatalf("mcp command с ack: %v %s", bad, txt)
	}
}

// Посев TRACKER: пункты на месте, оба списка выключены; включённый DoD в block не даёт закрыть задачу.
func TestTrackerSeed(t *testing.T) {
	st := ruleStore(t)
	ctx := context.Background()
	if err := st.SeedTrackerChecklists(ctx); err != nil { // проекта ещё нет — молча ничего
		t.Fatal(err)
	}
	if _, err := st.CreateProject(ctx, ProjectInput{Key: "tracker", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // повторный вызов ничего не меняет
		if err := st.SeedTrackerChecklists(ctx); err != nil {
			t.Fatal(err)
		}
	}
	cl, err := st.Checklists(ctx, "tracker")
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]int{fieldDoR: 6, fieldDoD: 7} {
		v := cl[k]
		req := 0
		for _, it := range v.Items {
			if it.Required {
				req++
			}
		}
		if v.Enabled || v.Mode != "none" || len(v.Items) != want || req == 0 || req > 2 {
			t.Fatalf("%s: %+v", k, v)
		}
	}
	tk := ruleTask(t, st, "tracker", "in_progress", nil)
	done := "done"
	if _, err := st.Update(ctx, tk.ID, Patch{Status: &done}); err != nil {
		t.Fatalf("выключенный посев мешает закрыть: %v", err)
	}
	tk = ruleTask(t, st, "tracker", "in_progress", nil)
	if _, err := st.SetChecklists(ctx, "tracker", map[string]ChecklistCfg{fieldDoD: {Enabled: true, Mode: "block", Items: cl[fieldDoD].Items}}, "test"); err != nil {
		t.Fatal(err)
	}
	_, err = st.Update(ctx, tk.ID, Patch{Status: &done})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Review passed") || !strings.Contains(err.Error(), "Tests are green") {
		t.Fatalf("закрытие без отметок: %v", err)
	}
	// Правки владельца посев не затирает.
	if _, err := st.SetChecklists(ctx, "tracker", map[string]ChecklistCfg{fieldDoR: {Mode: "none", Items: []ChecklistItem{{ID: "x", Text: "X"}}}}, "test"); err != nil {
		t.Fatal(err)
	}
	st.SeedTrackerChecklists(ctx)
	if cl, _ = st.Checklists(ctx, "tracker"); len(cl[fieldDoR].Items) != 1 {
		t.Fatalf("посев затёр правку: %+v", cl[fieldDoR])
	}
}

// seedChecklistJQL: в infra включён только DoD (режим none, чтобы сидеть без проверок), в web списков нет.
// x — обязательный пункт отмечен, y — ничего, z — отмечен только необязательный.
func seedChecklistJQL(t *testing.T, s *Store) map[string]int64 {
	t.Helper()
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "web", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetChecklists(ctx, "infra", map[string]ChecklistCfg{fieldDoD: {Enabled: true, Mode: "none", Items: ruleItems}}, "test"); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, c := range []struct {
		key, project string
		tick         []string
	}{{"x", "infra", []string{"tests"}}, {"y", "infra", nil}, {"z", "infra", []string{"docs"}}, {"w", "web", nil}} {
		id := mk(t, s, c.key, func(n *NewTask) { n.Project = c.project })
		ids[c.key] = id
		if len(c.tick) > 0 {
			if _, err := s.Update(ctx, id, Patch{Fields: map[string]ChecklistOps{fieldDoD: {Check: c.tick}}, Author: "test"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return ids
}

var checklistJQLCases = []struct{ jql, want string }{
	{`dod = met`, "x"},
	{`dod = unmet`, "y z"},
	{`dod != met`, "y z w"},
	{`dod != unmet`, "x w"},
	{`dod IS EMPTY`, "w"},
	{`dod IS NOT EMPTY`, "x y z"},
	{`dod IN (met, unmet)`, "x y z"},
	{`dor = met`, ""},
	{`dor = unmet`, ""},
	{`dor IS EMPTY`, "x y z w"},
	{`dor != met`, "x y z w"},
	{`dod = met AND project = infra`, "x"},
	{`NOT dod = met AND project = infra`, "y z"},
}

func titlesOf(t *testing.T, s *Store, jql string) string {
	t.Helper()
	res, err := s.Search(context.Background(), SearchInput{JQL: jql + " ORDER BY created"})
	if err != nil {
		t.Fatalf("%s: %v", jql, err)
	}
	var out []string
	for _, x := range res.Tasks {
		out = append(out, x.Title)
	}
	return strings.Join(out, " ")
}

func TestJQLChecklist(t *testing.T) {
	s := newTestStore(t)
	seedChecklistJQL(t, s)
	for _, c := range checklistJQLCases {
		if got := titlesOf(t, s, c.jql); got != c.want {
			t.Errorf("%s: %q, ждали %q", c.jql, got, c.want)
		}
	}
	for _, bad := range []string{`dod = maybe`, `dod > met`} {
		if _, err := s.Search(context.Background(), SearchInput{JQL: bad}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	// Включённый DoR в web: появляется у его задач, у infra по-прежнему пуст.
	if _, err := s.SetChecklists(context.Background(), "web", map[string]ChecklistCfg{fieldDoR: {Enabled: true, Mode: "none", Items: ruleItems}}, "test"); err != nil {
		t.Fatal(err)
	}
	if got := titlesOf(t, s, `dor = unmet`); got != "w" {
		t.Errorf("dor = unmet: %q", got)
	}
	if got := titlesOf(t, s, `dor IS EMPTY`); got != "x y z" {
		t.Errorf("dor IS EMPTY: %q", got)
	}
	// Подсказки: поля и значения берутся из реестра.
	r := sg(t, s, "do|")
	if find(r, "dor") == nil || find(r, "dod") == nil {
		t.Errorf("подсказки полей: %v", texts(r))
	}
	if r := sg(t, s, "dod = |"); find(r, "met") == nil || find(r, "unmet") == nil {
		t.Errorf("подсказки значений: %v", texts(r))
	}
}

// Создание сразу в спринт — выход из Backlog: DoR проверяется как на переходе.
func TestTransitionRulesCreateIntoSprint(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"block", "warn", "none", "off"} {
		t.Run(mode, func(t *testing.T) {
			st := ruleStore(t)
			if _, err := st.CreateSprint(ctx, SprintInput{Name: ptr("S"), Author: "test"}); err != nil {
				t.Fatal(err)
			}
			if mode != "off" {
				setList(t, st, "alpha", fieldDoR, mode, true)
			}
			mk := func(sprint string, ack bool) (*Task, error) {
				return st.Create(ctx, NewTask{Title: "T", Project: "alpha", Sprint: sprint, AckWarnings: ack, Author: "test"})
			}
			if tk, err := mk("", false); err != nil || tk.Status != "todo" { // в бэклог — без проверок
				t.Fatalf("в бэклог: %v", err)
			}
			switch mode {
			case "block":
				for _, ack := range []bool{false, true} {
					if _, err := mk("S", ack); !errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "Tests green") {
						t.Fatalf("block ack=%v: %v", ack, err)
					}
				}
			case "warn":
				if _, err := mk("S", false); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "Tests green") {
					t.Fatalf("warn: %v", err)
				}
				tk, err := mk("S", true)
				if err != nil || tk.Status != "ready" || len(tk.Warnings) != 1 || !logHas(t, st, tk.ID, "Moved with unmet DoR: Tests green") {
					t.Fatalf("warn с ack: %v %+v", err, tk)
				}
			default:
				tk, err := mk("S", false)
				if err != nil || tk.Status != "ready" || len(tk.Warnings) != 0 {
					t.Fatalf("%s: %v %+v", mode, err, tk)
				}
			}
			var n int
			st.db.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&n)
			want := map[string]int{"block": 1, "warn": 2, "none": 2, "off": 2}[mode]
			if n != want {
				t.Fatalf("задач %d, ждали %d: отказ не должен оставлять задачу", n, want)
			}
		})
	}
	// REST и MCP принимают ack_warnings при создании.
	_, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn", "items": dodItems}}, 200)
	call(t, srv, "POST", "/api/sprints", map[string]any{"name": "S"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "T", "project": "alpha", "sprint": "S"}, 409)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "T", "project": "alpha", "sprint": "S", "ack_warnings": true}, 201)
	txt, bad := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"author": "claude-dev", "title": "T", "project": "alpha", "sprint": "S"}}))
	if !bad || !strings.Contains(txt, "ack_warnings") {
		t.Fatalf("mcp без ack: %v %s", bad, txt)
	}
	if txt, bad = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"author": "claude-dev", "title": "T", "project": "alpha", "sprint": "S", "ack_warnings": true}})); bad {
		t.Fatalf("mcp с ack: %s", txt)
	}
}

// Пакет, где есть и мягкие, и жёсткие отказы, отвечает 400 со всеми причинами; одни мягкие — 409.
func TestTransitionRulesMixedBatchStatus(t *testing.T) {
	st := ruleStore(t)
	ctx := context.Background()
	hardT := ruleTask(t, st, "alpha", "in_progress", nil)
	softT := ruleTask(t, st, "beta", "in_progress", nil)
	setList(t, st, "alpha", fieldDoD, "block", true)
	setList(t, st, "beta", fieldDoD, "warn", true)
	_, err := st.BulkEdit(ctx, BulkInput{IDs: []int64{hardT.ID, softT.ID}, Status: "done", Author: "test"})
	var be *BulkError
	if !errors.As(err, &be) || len(be.Failures) != 2 || !errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) {
		t.Fatalf("смешанный пакет: %v", err)
	}
	if _, err = st.BulkEdit(ctx, BulkInput{IDs: []int64{softT.ID}, Status: "done", Author: "test"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("только мягкие: %v", err)
	}
	// Повтор смешанного пакета с ack остаётся 400: жёсткий отказ не снимается.
	if _, err = st.BulkEdit(ctx, BulkInput{IDs: []int64{hardT.ID, softT.ID}, Status: "done", AckWarnings: true, Author: "test"}); !errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) {
		t.Fatalf("повтор с ack: %v", err)
	}
}

// Завершение спринта и смена процесса проекта — административные переносы: списки их не проверяют.
func TestTransitionRulesAdminMovesBypass(t *testing.T) {
	ctx := context.Background()
	st := ruleStore(t)
	sp, err := st.CreateSprint(ctx, SprintInput{Name: ptr("S"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	a := mkIn(t, st, "alpha", "S")
	b := mkIn(t, st, "alpha", "S")
	if _, err := st.StartSprint(ctx, sp.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	done := "done"
	if _, err := st.Update(ctx, b, Patch{Status: &done, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	setList(t, st, "alpha", fieldDoR, "block", true)
	setList(t, st, "alpha", fieldDoD, "block", true)
	res, err := st.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "new", Author: "test"})
	if err != nil || len(res.Moved) != 1 || res.Moved[0].ID != a {
		t.Fatalf("завершение с переносом: %v %+v", err, res)
	}
	// Смена процесса проекта: карточки уезжают в другую категорию без проверок.
	s2, wf := flowStore(t)
	setList(t, s2, "infra", fieldDoR, "block", true)
	setList(t, s2, "infra", fieldDoD, "block", true)
	x := mk(t, s2, "x", func(n *NewTask) { n.Project = "infra" })
	y := mk(t, s2, "y", func(n *NewTask) { n.Project = "infra" })
	setStatusUnchecked(t, s2, y, "in_progress")
	if _, err := s2.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: wf.ID,
		Mapping: map[string]string{"todo": "doing", "in_progress": "shipped"}, Author: "test"}); err != nil {
		t.Fatalf("смена процесса: %v", err)
	}
	if got := status(t, s2, x); got != "doing" {
		t.Fatalf("x: %s", got)
	}
	if got := status(t, s2, y); got != "shipped" {
		t.Fatalf("y: %s", got)
	}
}

func mkIn(t *testing.T, st *Store, project, sprint string) int64 {
	t.Helper()
	tk, err := st.Create(context.Background(), NewTask{Title: "T", Project: project, Sprint: sprint, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return tk.ID
}

func setStatusUnchecked(t *testing.T, st *Store, id int64, status string) {
	t.Helper()
	if _, err := st.db.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, status, id); err != nil {
		t.Fatal(err)
	}
}

// Возврат из cancelled в работу — не выход из Backlog: DoR на нём не срабатывает (rules.go).
func TestTransitionRulesCancelledReopenSkipsDoR(t *testing.T) {
	st := ruleStore(t)
	setList(t, st, "alpha", fieldDoR, "block", true)
	tk := ruleTask(t, st, "alpha", "todo", nil)
	for _, to := range []string{"cancelled", "in_progress"} {
		if _, err := st.Update(context.Background(), tk.ID, Patch{Status: &to, Author: "test"}); err != nil {
			t.Fatalf("→ %s: %v", to, err)
		}
	}
}

// unmet — структура, а не строка: пункт с «; » в тексте остаётся одним; у пакета то же в failures.
func TestWarnUnmetStructured(t *testing.T) {
	_, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{
		"cf_dod": map[string]any{"enabled": true, "mode": "warn", "items": []map[string]any{
			{"id": "a", "text": "Tests; docs", "required": true}, {"id": "b", "text": "Second", "required": true}}}}, 200)
	id := newTaskIn(t, srv, "alpha")
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"status": "in_progress"}, 200)
	var e struct {
		Warnings []string    `json:"warnings"`
		Unmet    []UnmetList `json:"unmet"`
	}
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"status": "done"}, 409), &e)
	if len(e.Unmet) != 1 || e.Unmet[0].Field != "cf_dod" || e.Unmet[0].Label != "DoD" ||
		strings.Join(e.Unmet[0].Items, "|") != "Tests; docs|Second" || len(e.Warnings) != 1 {
		t.Fatalf("unmet: %+v", e)
	}
	var bulk struct {
		Failures []BulkFailure `json:"failures"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{id}, "status": "done"}, 409), &bulk)
	if len(bulk.Failures) != 1 || len(bulk.Failures[0].Unmet) != 1 || len(bulk.Failures[0].Unmet[0].Items) != 2 {
		t.Fatalf("bulk unmet: %+v", bulk)
	}
}

// Отметка с id, которого нет в шаблоне, не считается ни в проверке, ни в n / m.
func TestStaleTicksIgnored(t *testing.T) {
	st := ruleStore(t)
	ctx := context.Background()
	setList(t, st, "alpha", fieldDoD, "block", true)
	tk := ruleTask(t, st, "alpha", "in_progress", map[string][]string{fieldDoD: {"tests", "docs"}})
	items := []ChecklistItem{{ID: "tests-new", Text: "Tests green", Required: true}, {ID: "docs", Text: "Docs updated"}}
	if _, err := st.SetChecklists(ctx, "alpha", map[string]ChecklistCfg{fieldDoD: {Enabled: true, Mode: "block", Items: items}}, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	b := got.Fields[fieldDoD]
	if b.Progress.Done != 1 || b.Progress.RequiredLeft != 1 {
		t.Fatalf("прогресс: %+v", b.Progress)
	}
	done := "done"
	if _, err := st.Update(ctx, tk.ID, Patch{Status: &done, Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("block должен отказать: %v", err)
	}
}
