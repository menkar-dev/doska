package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// DOSKA-248: смена ключа статуса по номеру. Карточки, журнал и сохранённые фильтры идут за новым ключом, старый
// ключ отказывается списком допустимых; без номера прежнее поведение — «удалить и добавить».
func TestWorkflowStatusKeyRename(t *testing.T) {
	srv := newTestServer(t)
	var wf service.WorkflowView
	json.Unmarshal(call(t, srv, "POST", "/api/workflows", map[string]any{"name": "Flow248", "copy_from": 1, "author": "claude-dev"}, 201), &wf)
	call(t, srv, "POST", "/api/projects", map[string]any{"key": "r2", "name": "R2", "prefix": "RTWO", "workflow_id": wf.ID}, 201)
	var task service.TaskDTO
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Moves nowhere", "project": "r2", "author": "claude-dev"}, 201), &task)
	call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", task.ID), map[string]any{"status": "in_progress", "author": "claude-dev"}, 200)
	call(t, srv, "POST", "/api/filters", map[string]any{"name": "Working", "jql": "project = r2 AND status = in_progress"}, 201)
	path := fmt.Sprintf("/api/workflows/%d", wf.ID)

	put := func(mut func(ss []map[string]any) []map[string]any, dry bool, code int) []byte {
		t.Helper()
		var cur struct {
			Statuses    []map[string]any `json:"statuses"`
			Transitions []map[string]any `json:"transitions"`
		}
		json.Unmarshal(call(t, srv, "GET", path, nil, 200), &cur)
		ss := mut(cur.Statuses)
		return call(t, srv, "PUT", path, map[string]any{"name": "Flow248", "statuses": ss, "transitions": cur.Transitions, "dry_run": dry, "author": "claude-dev"}, code)
	}
	rekey := func(from, to string, withID bool) func([]map[string]any) []map[string]any {
		return func(ss []map[string]any) []map[string]any {
			for _, s := range ss {
				if s["key"] == from {
					s["key"] = to
					if !withID {
						delete(s, "id")
					}
				}
			}
			return ss
		}
	}

	// Предпросмотр: переименование видно, ничего не переезжает, ничего не записано.
	var plan service.WorkflowPlanDTO
	json.Unmarshal(put(rekey("in_progress", "doing", true), true, 200), &plan)
	if len(plan.Moves) != 0 || plan.Moved != 0 || len(plan.Changes) != 1 || !strings.Contains(plan.Changes[0], "«in_progress»") || !strings.Contains(plan.Changes[0], "«doing»") {
		t.Fatalf("предпросмотр переименования: %+v", plan)
	}
	if !strings.Contains(string(call(t, srv, "GET", fmt.Sprintf("/api/tasks/%d", task.ID), nil, 200)), `"status":"in_progress"`) {
		t.Fatal("предпросмотр записал статус")
	}

	// Применение.
	json.Unmarshal(put(rekey("in_progress", "doing", true), false, 200), &plan)
	if !plan.Applied || plan.Moved != 0 {
		t.Fatalf("применение: %+v", plan)
	}
	if got := string(call(t, srv, "GET", fmt.Sprintf("/api/tasks/%d", task.ID), nil, 200)); !strings.Contains(got, `"status":"doing"`) {
		t.Fatalf("карточка не под новым ключом: %s", got)
	}
	if got := string(call(t, srv, "GET", "/api/search?jql="+strings.ReplaceAll("project = r2 AND status = doing", " ", "%20"), nil, 200)); !strings.Contains(got, "Moves nowhere") {
		t.Fatalf("JQL с новым ключом не нашёл карточку: %s", got)
	}
	if got := string(call(t, srv, "GET", "/api/filters", nil, 200)); !strings.Contains(got, "status = doing") || strings.Contains(got, "in_progress") {
		t.Fatalf("фильтр не показывает новый ключ: %s", got)
	}
	if got := string(call(t, srv, "GET", fmt.Sprintf("/api/tasks/%d/events", task.ID), nil, 200)); !strings.Contains(got, "doing") || strings.Contains(got, "in_progress") {
		t.Fatalf("журнал карточки: %s", got)
	}
	if got := string(call(t, srv, "GET", "/api/audit?limit=5", nil, 200)); !strings.Contains(got, "key «in_progress» renamed to «doing»") {
		t.Fatalf("журнал настроек: %s", got)
	}

	// Перестановка ключей местами идёт одним сохранением.
	put(func(ss []map[string]any) []map[string]any {
		var a, b map[string]any
		for _, s := range ss {
			switch s["key"] {
			case "doing":
				a = s
			case "done":
				b = s
			}
		}
		a["key"], b["key"] = "done", "doing"
		return ss
	}, false, 200)
	if got := string(call(t, srv, "GET", fmt.Sprintf("/api/tasks/%d", task.ID), nil, 200)); !strings.Contains(got, `"status":"done"`) {
		t.Fatalf("после обмена ключей карточка осталась в том же статусе, ключ другой: %s", got)
	}
	put(func(ss []map[string]any) []map[string]any {
		for _, s := range ss {
			switch s["key"] {
			case "doing":
				s["key"] = "done"
			case "done":
				s["key"] = "doing"
			}
		}
		return ss
	}, false, 200)

	// Чужой номер и ключ, занятый удаляемым статусом, отказывают.
	call2 := func(mut func([]map[string]any) []map[string]any, want string) {
		t.Helper()
		if got := string(put(mut, true, 400)); !strings.Contains(got, want) {
			t.Fatalf("отказ %q: %s", want, got)
		}
	}
	call2(func(ss []map[string]any) []map[string]any { ss[0]["id"] = 999999; return ss }, "999999")
	call2(func(ss []map[string]any) []map[string]any {
		var out []map[string]any
		for _, s := range ss {
			switch s["key"] {
			case "todo":
				continue
			case "cancelled":
				s["key"] = "todo"
			}
			out = append(out, s)
		}
		return out
	}, "todo")
	call2(rekey("doing", "Bad Key", true), "Bad Key")

	// Ключ, которого нет ни в одном процессе, отказывает списком допустимых.
	put(rekey("doing", "labor248", true), false, 200)
	old := call(t, srv, "GET", "/api/search?jql="+strings.ReplaceAll("project = r2 AND status = doing", " ", "%20"), nil, 400)
	if !strings.Contains(string(old), "labor248") {
		t.Fatalf("отказ старому ключу без списка допустимых: %s", old)
	}
	if got := string(call(t, srv, "GET", "/api/filters", nil, 200)); !strings.Contains(got, "status = labor248") {
		t.Fatalf("фильтр не пошёл за вторым переименованием: %s", got)
	}

	// Без номера — прежнее поведение: старый ключ уходит со своими карточками, новый добавляется, нужен mapping.
	var np service.WorkflowPlanDTO
	json.Unmarshal(put(rekey("labor248", "doing_two", false), true, 200), &np)
	if len(np.Moves) != 1 || !np.Moves[0].Required || np.Moves[0].Count != 1 {
		t.Fatalf("без номера ожидался обязательный переезд: %+v", np)
	}
}
