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
	json.Unmarshal(call(t, srv, "POST", "/api/workflows", map[string]any{"name": "Flow248", "author": "claude-dev",
		"statuses": []map[string]any{
			{"key": "todo", "label": "Backlog", "category": "backlog", "color": "#868e96"},
			{"key": "working248", "label": "Working", "category": "active", "color": "#3b5bdb"},
			{"key": "done", "label": "Done", "category": "done", "color": "#2b8a3e"},
			{"key": "dropped", "label": "Dropped", "category": "cancelled", "color": "#adb5bd"},
		}}, 201), &wf)
	call(t, srv, "POST", "/api/projects", map[string]any{"key": "r2", "name": "R2", "prefix": "RTWO", "workflow_id": wf.ID}, 201)
	var task service.TaskDTO
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Moves nowhere", "project": "r2", "author": "claude-dev"}, 201), &task)
	taskPath := fmt.Sprintf("/api/tasks/%d", task.ID)
	call(t, srv, "PATCH", taskPath, map[string]any{"status": "working248", "author": "claude-dev"}, 200)
	call(t, srv, "POST", "/api/filters", map[string]any{"name": "Working", "jql": "project = r2 AND status = working248"}, 201)
	path := fmt.Sprintf("/api/workflows/%d", wf.ID)
	search := func(jql string, code int) string {
		return string(call(t, srv, "GET", "/api/search?jql="+strings.ReplaceAll(jql, " ", "%20"), nil, code))
	}

	// put присылает процесс как его отдал GET, с правкой mut; переходы идут за новыми ключами своих статусов.
	put := func(mut func(ss []map[string]any) []map[string]any, dry bool, code int) []byte {
		t.Helper()
		var cur struct {
			Statuses    []map[string]any `json:"statuses"`
			Transitions []map[string]any `json:"transitions"`
		}
		json.Unmarshal(call(t, srv, "GET", path, nil, 200), &cur)
		keyOf := map[any]any{}
		for _, s := range cur.Statuses {
			keyOf[s["id"]] = s["key"]
		}
		ss := mut(cur.Statuses)
		newKey := map[any]any{}
		for _, s := range ss {
			if old, ok := keyOf[s["id"]]; ok {
				newKey[old] = s["key"]
			}
		}
		for _, tr := range cur.Transitions {
			if k, ok := newKey[tr["from"]]; ok {
				tr["from"] = k
			}
			if k, ok := newKey[tr["to"]]; ok {
				tr["to"] = k
			}
		}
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

	put(func(ss []map[string]any) []map[string]any {
		for _, s := range ss {
			if s["key"] == "working248" {
				s["label"] = "Working hard"
			}
		}
		return ss
	}, false, 200)

	// Предпросмотр: переименование видно, ничего не переезжает, ничего не записано.
	var plan service.WorkflowPlanDTO
	json.Unmarshal(put(rekey("working248", "doing", true), true, 200), &plan)
	if len(plan.Moves) != 0 || plan.Moved != 0 || len(plan.Changes) != 1 || !strings.Contains(plan.Changes[0], "«working248»") || !strings.Contains(plan.Changes[0], "«doing»") {
		t.Fatalf("предпросмотр переименования: %+v", plan)
	}
	if got := string(call(t, srv, "GET", taskPath, nil, 200)); !strings.Contains(got, `"status":"working248"`) {
		t.Fatalf("предпросмотр записал статус: %s", got)
	}

	// Применение: карточка, JQL, журнал, фильтр и аудит.
	plan = service.WorkflowPlanDTO{}
	json.Unmarshal(put(rekey("working248", "doing", true), false, 200), &plan)
	if !plan.Applied || plan.Moved != 0 {
		t.Fatalf("применение: %+v", plan)
	}
	if got := string(call(t, srv, "GET", taskPath, nil, 200)); !strings.Contains(got, `"status":"doing"`) {
		t.Fatalf("карточка не под новым ключом: %s", got)
	}
	if got := search("project = r2 AND status = doing", 200); !strings.Contains(got, "Moves nowhere") {
		t.Fatalf("JQL с новым ключом не нашёл карточку: %s", got)
	}
	if got := search("project = r2 AND status = working248", 400); !strings.Contains(got, "doing") {
		t.Fatalf("отказ старому ключу без списка допустимых: %s", got)
	}
	if got := string(call(t, srv, "GET", "/api/filters", nil, 200)); !strings.Contains(got, "status = doing") || strings.Contains(got, "working248") {
		t.Fatalf("фильтр не показывает новый ключ: %s", got)
	}
	if got := string(call(t, srv, "GET", taskPath+"/events", nil, 200)); !strings.Contains(got, "Backlog → Working") {
		t.Fatalf("запись журнала карточки пропала: %s", got)
	}
	// Старая запись настроек, написанная под прежним ключом, читается под новым.
	if got := string(call(t, srv, "GET", "/api/audit?limit=10", nil, 200)); !strings.Contains(got, "status doing renamed: «Working» → «Working hard»") || strings.Contains(got, "status working248") {
		t.Fatalf("старая запись настроек: %s", got)
	}
	if got := string(call(t, srv, "GET", "/api/audit?limit=10", nil, 200)); !strings.Contains(got, "key «working248» renamed to «doing»") {
		t.Fatalf("журнал настроек: %s", got)
	}

	// Ключи меняются местами одним сохранением: статус и карточка те же, ключ другой.
	swap := func(ss []map[string]any) []map[string]any {
		for _, s := range ss {
			switch s["key"] {
			case "doing":
				s["key"] = "done"
			case "done":
				s["key"] = "doing"
			}
		}
		return ss
	}
	put(swap, false, 200)
	if got := string(call(t, srv, "GET", taskPath, nil, 200)); !strings.Contains(got, `"status":"done"`) {
		t.Fatalf("после обмена ключей: %s", got)
	}
	put(swap, false, 200)

	// Чужой номер, ключ из удаляемого статуса и кривой ключ отказывают.
	refuse := func(mut func([]map[string]any) []map[string]any, want string) {
		t.Helper()
		if got := string(put(mut, true, 400)); !strings.Contains(got, want) {
			t.Fatalf("отказ без %q: %s", want, got)
		}
	}
	refuse(func(ss []map[string]any) []map[string]any { ss[0]["id"] = 999999; return ss }, "999999")
	refuse(func(ss []map[string]any) []map[string]any {
		var out []map[string]any
		for _, s := range ss {
			switch s["key"] {
			case "dropped":
				continue
			case "done":
				s["key"] = "dropped"
			}
			out = append(out, s)
		}
		return out
	}, "dropped")
	refuse(rekey("doing", "Bad Key", true), "Bad Key")

	// Без номера — прежнее поведение: старый ключ уходит со своими карточками, новый добавляется, нужен mapping.
	var np service.WorkflowPlanDTO
	json.Unmarshal(put(rekey("doing", "doing_two", false), true, 200), &np)
	if len(np.Moves) != 1 || !np.Moves[0].Required || np.Moves[0].Count != 1 {
		t.Fatalf("без номера ожидался обязательный переезд: %+v", np)
	}
}
