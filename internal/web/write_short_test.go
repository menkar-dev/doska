package web

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/view"
)

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func hasAll(got []string, want ...string) bool {
	for _, w := range want {
		if !view.HasKey(got, w) {
			return false
		}
	}
	return true
}

// TestMCPWriteShort — пять записывающих инструментов отвечают коротко, verbose возвращает прежний ответ.
func TestMCPWriteShort(t *testing.T) {
	srv := newTestServer(t)
	run := func(name string, args map[string]any) (map[string]any, string, bool) {
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
		var m map[string]any
		if !isErr {
			if err := json.Unmarshal([]byte(txt), &m); err != nil {
				t.Fatalf("%s: %v: %s", name, err, txt)
			}
		}
		return m, txt, isErr
	}
	a := "claude-test"

	c, txt, isErr := run("create_task", map[string]any{"author": a, "title": "Первая", "project": "infra", "estimate": 3, "priority": "P0"})
	if isErr || c["key"] != "INF-1" || c["id"] == nil || c["updated_at"] == nil || c["status"] == nil {
		t.Fatalf("create_task short: %s", txt)
	}
	if !hasAll(strs(c["changed"]), "title", "project", "estimate", "priority") || len(strs(c["ignored"])) != 0 {
		t.Fatalf("create_task changed/ignored: %s", txt)
	}
	for _, k := range []string{"title", "description", "status_label"} {
		if _, ok := c[k]; ok {
			t.Fatalf("create_task: в коротком ответе поле %q: %s", k, txt)
		}
	}
	cv, _, _ := run("create_task", map[string]any{"author": a, "title": "Вторая", "project": "infra", "estimate": 1, "verbose": true})
	if cv["title"] != "Вторая" || cv["status_label"] == nil {
		t.Fatalf("create_task verbose: %v", cv)
	}

	// changed — применённое (в т.ч. следствие), ignored — переданное без эффекта.
	u, txt, isErr := run("update_task", map[string]any{"author": a, "id": "INF-1", "assignee": "claude-dev", "priority": "P0", "comment": "беру"})
	if isErr || u["key"] != "INF-1" {
		t.Fatalf("update_task short: %s", txt)
	}
	if ch := strs(u["changed"]); !hasAll(ch, "assignee", "comment") || view.HasKey(ch, "priority") {
		t.Fatalf("changed: %s", txt)
	}
	if ig := strs(u["ignored"]); len(ig) != 1 || ig[0] != "priority" {
		t.Fatalf("ignored: %s", txt)
	}
	if _, ok := u["description"]; ok {
		t.Fatalf("update_task: карточка в коротком ответе: %s", txt)
	}
	u2, _, _ := run("update_task", map[string]any{"author": a, "id": "INF-1", "assignee": "claude-dev"})
	if len(strs(u2["changed"])) != 0 || !view.HasKey(strs(u2["ignored"]), "assignee") || u2["updated_at"] == nil {
		t.Fatalf("повторная правка: %v", u2)
	}
	uv, _, _ := run("update_task", map[string]any{"author": a, "id": "INF-1", "refs": "ветка x", "verbose": true})
	if uv["refs"] != "ветка x" || uv["title"] != "Первая" {
		t.Fatalf("update_task verbose: %v", uv)
	}

	cm, txt, isErr := run("add_comment", map[string]any{"author": a, "id": "INF-1", "text": "коммит abc"})
	if isErr || cm["key"] != "INF-1" || cm["comment_id"] == nil || !view.HasKey(strs(cm["changed"]), "comment") {
		t.Fatalf("add_comment short: %s", txt)
	}
	cmv, _, _ := run("add_comment", map[string]any{"author": a, "id": "INF-1", "text": "ещё", "verbose": true})
	if cmv["text"] != "ещё" || cmv["kind"] != "comment" {
		t.Fatalf("add_comment verbose: %v", cmv)
	}

	l, txt, isErr := run("link_tasks", map[string]any{"author": a, "from": "INF-1", "type": "relates_to", "to": "INF-2"})
	if isErr || l["key"] != "INF-1" || !view.HasKey(strs(l["changed"]), "link") {
		t.Fatalf("link_tasks short: %s", txt)
	}
	lv, _, _ := run("link_tasks", map[string]any{"author": a, "from": "INF-1", "type": "blocks", "to": "INF-2", "verbose": true})
	if lv["blocks"] == nil || lv["relates_to"] == nil {
		t.Fatalf("link_tasks verbose: %v", lv)
	}

	b, txt, isErr := run("bulk_update", map[string]any{"author": a, "ids": []any{"INF-1", "INF-2"}, "assignee": "claude-x", "priority": "P0", "dry_run": true})
	if isErr || b["count"].(float64) != 2 || b["dry_run"] != true {
		t.Fatalf("bulk short: %s", txt)
	}
	ts := b["tasks"].([]any)
	t0 := ts[0].(map[string]any)
	if t0["key"] != "INF-1" || t0["updated_at"] == nil || !view.HasKey(strs(t0["changed"]), "assignee") || !view.HasKey(strs(t0["ignored"]), "priority") {
		t.Fatalf("bulk запись INF-1: %v", t0)
	}
	if _, ok := t0["title"]; ok {
		t.Fatalf("bulk: title в коротком: %v", t0)
	}
	if t1 := ts[1].(map[string]any); !view.HasKey(strs(t1["changed"]), "priority") {
		t.Fatalf("bulk запись INF-2 (P2→P0): %v", t1)
	}
	bv, _, _ := run("bulk_update", map[string]any{"author": a, "ids": []any{"INF-1"}, "assignee": "claude-dev", "verbose": true})
	if bv["tasks"].([]any)[0].(map[string]any)["title"] != "Первая" {
		t.Fatalf("bulk verbose: %v", bv)
	}
}

// TestMCPWriteShortSize — замер: ответ update_task на карточке с длинным журналом.
func TestMCPWriteShortSize(t *testing.T) {
	srv := newTestServer(t)
	tool := func(name string, args map[string]any) string {
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
		if isErr {
			t.Fatal(txt)
		}
		return txt
	}
	tool("create_task", map[string]any{"author": "claude-test", "title": "Длинный журнал", "project": "infra", "estimate": 3,
		"description": strings.Repeat("Описание карточки. ", 60)})
	for i := 0; i < 40; i++ {
		tool("add_comment", map[string]any{"author": "claude-test", "id": "INF-1",
			"text": fmt.Sprintf("Отчёт %d: %s", i, strings.Repeat("коммит и прогон тестов, ", 12))})
	}
	short := tool("update_task", map[string]any{"author": "claude-test", "id": "INF-1", "assignee": "claude-dev"})
	full := tool("update_task", map[string]any{"author": "claude-test", "id": "INF-1", "refs": "r", "verbose": true})
	t.Logf("update_task: verbose %d байт, коротко %d байт", len(full), len(short))
	if len(short)*3 > len(full) {
		t.Fatalf("короткий ответ не короче втрое: %d против %d", len(short), len(full))
	}
}

// TestRESTWriteDefaultUnchanged — REST без short отвечает прежней карточкой, с short — коротко.
func TestRESTWriteDefaultUnchanged(t *testing.T) {
	srv := newTestServer(t)
	var task map[string]any
	if err := json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Т", "project": "infra", "author": "claude-test"}, 201), &task); err != nil {
		t.Fatal(err)
	}
	if task["title"] != "Т" || task["status_label"] == nil || task["updated_at"] == nil {
		t.Fatalf("POST по умолчанию — не карточка: %v", task)
	}
	var sc map[string]any
	json.Unmarshal(call(t, srv, "POST", "/api/tasks?short=1", map[string]any{"title": "Т2", "project": "infra", "author": "claude-test"}, 201), &sc)
	if sc["key"] != "INF-2" || sc["id"] == nil || sc["title"] != nil || !view.HasKey(strs(sc["changed"]), "title") {
		t.Fatalf("POST short: %v", sc)
	}

	var full map[string]any
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/INF-1", map[string]any{"assignee": "claude-dev", "author": "claude-test"}, 200), &full)
	if full["assignee"] != "claude-dev" || full["title"] != "Т" || full["updated_at"] == nil || full["changed"] != nil {
		t.Fatalf("PATCH по умолчанию изменился: %v", full)
	}
	var short map[string]any
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/INF-1?short=1", map[string]any{"assignee": "claude-dev", "priority": "P2", "author": "claude-test"}, 200), &short)
	if short["title"] != nil || short["updated_at"] == nil || len(strs(short["changed"])) != 0 || len(strs(short["ignored"])) != 2 {
		t.Fatalf("PATCH short: %v", short)
	}

	var cm map[string]any
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/INF-1/comments", map[string]any{"author": "claude-test", "text": "x"}, 201), &cm)
	if cm["text"] != "x" || cm["key"] != nil {
		t.Fatalf("comment по умолчанию: %v", cm)
	}
	cm = nil
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/INF-1/comments?short=1", map[string]any{"author": "claude-test", "text": "y"}, 201), &cm)
	if cm["key"] != "INF-1" || cm["comment_id"] == nil {
		t.Fatalf("comment short: %v", cm)
	}

	var bk map[string]any
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []any{"INF-1"}, "priority": "P0", "author": "claude-test"}, 200), &bk)
	if bk["tasks"].([]any)[0].(map[string]any)["title"] != "Т" {
		t.Fatalf("bulk по умолчанию: %v", bk)
	}
	bk = nil
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk?short=1", map[string]any{"ids": []any{"INF-1", "INF-2"}, "priority": "P1", "author": "claude-test"}, 200), &bk)
	e := bk["tasks"].([]any)[0].(map[string]any)
	if bk["count"].(float64) != 2 || e["title"] != nil || !view.HasKey(strs(e["changed"]), "priority") {
		t.Fatalf("bulk short: %v", bk)
	}

	var ln map[string]any
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/INF-1/links?short=1", map[string]any{"type": "relates_to", "to": "INF-2", "author": "claude-test"}, 200), &ln)
	if ln["key"] != "INF-1" || !view.HasKey(strs(ln["changed"]), "link") {
		t.Fatalf("link short: %v", ln)
	}
}

// Ошибка перехода со списком допустимых — прежняя, verbose её не меняет.
func TestMCPWriteTransitionError(t *testing.T) {
	m := newAdminMCP(t)
	w := func(kv map[string]any) map[string]any { kv["author"] = "claude-a"; return kv }
	txt := m.ok("create_workflow", w(map[string]any{
		"name": "Строгий",
		"statuses": []map[string]any{
			{"key": "new", "label": "Новая", "category": "backlog"},
			{"key": "doing", "label": "Делаем", "category": "active"},
			{"key": "shipped", "label": "Выкачено", "category": "done"},
		},
		"transitions": []map[string]string{{"from": "new", "to": "doing"}, {"from": "doing", "to": "shipped"}},
	}))
	id := regexp.MustCompile(`"id": (\d+)`).FindStringSubmatch(txt)[1]
	m.ok("create_project", w(map[string]any{"key": "strict", "workflow_id": json.Number(id)}))
	m.ok("create_task", w(map[string]any{"project": "strict", "title": "A"}))
	for _, v := range []bool{false, true} {
		m.refused("update_task", w(map[string]any{"id": 1, "status": "shipped", "verbose": v}), "doing")
	}
}
