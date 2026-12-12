package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// addItems кладёт dodAdd в список задачи через REST и отдаёт id пунктов по тексту.
func addItems(t *testing.T, srv *httptest.Server, id int64, field string) map[string]string {
	t.Helper()
	patchList(t, srv, id, field, dodAdd, 200)
	out := map[string]string{}
	for _, it := range blockOf(t, srv, id, field).Items {
		out[it.Text] = it.ID
	}
	return out
}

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
			res, err := jql.ApplyCommand(ctx, st, jql.CommandInput{IDs: ids, Command: "state " + to, AckWarnings: ack, Author: "test"})
			if err != nil {
				return nil, err
			}
			return warnedIDs(res.Warnings), nil
		}},
		{"command-dryrun", func(t *testing.T, st *store.Store, ids []int64, ack bool) ([]int64, error) {
			res, err := jql.ApplyCommand(ctx, st, jql.CommandInput{IDs: ids, Command: "state " + to, AckWarnings: ack, DryRun: true, Author: "test"})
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

// Только DoD включён: выход из Backlog не проверяется, закрытие — да. Только DoR — зеркально. Через REST и MCP.
func TestTransitionRulesOnlyOneListRESTandMCP(t *testing.T) {
	for _, c := range []struct{ on, off, first, last string }{
		{"cf_dod", "cf_dor", "in_progress", "done"},
		{"cf_dor", "cf_dod", "in_progress", "done"},
	} {
		t.Run(c.on, func(t *testing.T) {
			_, srv := checklistBoard(t)
			call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{
				c.on: map[string]any{"enabled": true, "mode": "block"}}, 200)
			tool := func(name string, args map[string]any) (string, bool) {
				return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
			}
			patch := func(id int64, status string, code int) string {
				return string(call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"status": status}, code))
			}
			for _, via := range []string{"rest", "mcp"} {
				id := newTaskIn(t, srv, "alpha")
				items := addItems(t, srv, id, c.on)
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
					call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"check": []string{items["Tests green"]}}}}, 200)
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
		"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	id := newTaskIn(t, srv, "alpha")
	addItems(t, srv, id, "cf_dod")
	call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"status": "in_progress"}, 200)

	var e struct {
		Warnings []string `json:"warnings"`
	}
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"status": "done"}, 409), &e)
	if len(e.Warnings) != 1 || !strings.Contains(e.Warnings[0], "Tests green") {
		t.Fatalf("409: %+v", e)
	}
	var bulk struct {
		Failures []store.BulkFailure `json:"failures"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{id}, "status": "done"}, 409), &bulk)
	if len(bulk.Failures) != 1 || len(bulk.Failures[0].Warnings) != 1 {
		t.Fatalf("bulk 409: %+v", bulk)
	}
	json.Unmarshal(call(t, srv, "POST", "/api/command", map[string]any{"ids": []int64{id}, "command": "state done"}, 409), &bulk)
	if len(bulk.Failures) != 1 {
		t.Fatalf("command 409: %+v", bulk)
	}
	var got store.Task
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"status": "done", "ack_warnings": true}, 200), &got)
	if got.Status != "done" || len(got.Warnings) != 1 {
		t.Fatalf("200 с ack: %+v", got)
	}
	if !store.LogHas(t, st, id, "Moved with unmet DoD: Tests green") {
		t.Fatal("нет записи в журнале")
	}
	// Пакет с ack: warnings в итоге.
	id2 := newTaskIn(t, srv, "alpha")
	addItems(t, srv, id2, "cf_dod")
	call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id2), map[string]any{"status": "in_progress"}, 200)
	var br store.BulkResult
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{id2}, "status": "done", "ack_warnings": true}, 200), &br)
	if len(br.Warnings) != 1 || br.Warnings[0].ID != id2 {
		t.Fatalf("bulk с ack: %+v", br)
	}
	// MCP: ack_warnings в update_task, bulk_update, apply_command.
	tool := func(name string, args map[string]any) (string, bool) {
		return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
	}
	id3 := newTaskIn(t, srv, "alpha")
	addItems(t, srv, id3, "cf_dod")
	call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id3), map[string]any{"status": "in_progress"}, 200)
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

func TestJQLChecklist(t *testing.T) {
	s := store.NewTestStore(t)
	ids := seedChecklistJQL(t, s)
	for _, c := range checklistJQLCases {
		if got := titlesOf(t, s, c.jql); got != c.want {
			t.Errorf("%s: %q, ждали %q", c.jql, got, c.want)
		}
	}
	for _, bad := range []string{`dod = maybe`, `dod > met`} {
		if _, err := s.Search(context.Background(), store.SearchInput{JQL: bad}); !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	// Включённый DoR в web с обязательным пунктом у w: w unmet, у infra DoR по-прежнему пуст.
	if _, err := s.SetChecklists(context.Background(), "web", map[string]store.ChecklistCfg{store.FieldDoR: {Enabled: true, Mode: "none"}}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(context.Background(), ids["w"], store.Patch{Fields: map[string]store.ChecklistOps{store.FieldDoR: {Add: []store.ChecklistNew{{Text: "R", Required: true}}}}, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if got := titlesOf(t, s, `dor = unmet`); got != "w" {
		t.Errorf("dor = unmet: %q", got)
	}
	if got := titlesOf(t, s, `dor IS EMPTY`); got != "x y z v" {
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

// unmet — структура, а не строка: пункт с «; » в тексте остаётся одним; у пакета то же в failures.
func TestWarnUnmetStructured(t *testing.T) {
	_, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{
		"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	id := newTaskIn(t, srv, "alpha")
	patchList(t, srv, id, "cf_dod", map[string]any{"add": []map[string]any{{"text": "Tests; docs", "required": true}, {"text": "Second", "required": true}}}, 200)
	call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"status": "in_progress"}, 200)
	var e struct {
		Warnings []string          `json:"warnings"`
		Unmet    []store.UnmetList `json:"unmet"`
	}
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"status": "done"}, 409), &e)
	if len(e.Unmet) != 1 || e.Unmet[0].Field != "cf_dod" || e.Unmet[0].Label != "DoD" ||
		strings.Join(e.Unmet[0].Items, "|") != "Tests; docs|Second" || len(e.Warnings) != 1 {
		t.Fatalf("unmet: %+v", e)
	}
	var bulk struct {
		Failures []store.BulkFailure `json:"failures"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{id}, "status": "done"}, 409), &bulk)
	if len(bulk.Failures) != 1 || len(bulk.Failures[0].Unmet) != 1 || len(bulk.Failures[0].Unmet[0].Items) != 2 {
		t.Fatalf("bulk unmet: %+v", bulk)
	}
}
