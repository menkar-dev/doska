package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	doskamcp "github.com/menkar-dev/doska/internal/mcp"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type adminMCP struct {
	t    *testing.T
	st   *store.Store
	tool func(name string, args map[string]any) (string, bool)
}

func newAdminMCP(t *testing.T) *adminMCP {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return &adminMCP{t: t, st: st, tool: func(name string, args map[string]any) (string, bool) {
		return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
	}}
}

func (m *adminMCP) ok(name string, args map[string]any) string {
	m.t.Helper()
	txt, bad := m.tool(name, args)
	if bad {
		m.t.Fatalf("%s %v: %s", name, args, txt)
	}
	return txt
}

func (m *adminMCP) refused(name string, args map[string]any, want string) string {
	m.t.Helper()
	txt, bad := m.tool(name, args)
	if !bad || !strings.Contains(txt, want) {
		m.t.Fatalf("%s %v: ждали отказ с %q, получили bad=%v %s", name, args, want, bad, txt)
	}
	return txt
}

func TestMCPVersionsAndDailyWork(t *testing.T) {
	m := newAdminMCP(t)
	with := func(kv map[string]any) map[string]any {
		out := map[string]any{"author": "claude-a"}
		for k, v := range kv {
			out[k] = v
		}
		return out
	}
	m.ok("create_version", with(map[string]any{"project": "infra", "name": "1.0"}))
	m.ok("create_version", with(map[string]any{"project": "infra", "name": "2.0"}))

	txt := m.ok("update_version", with(map[string]any{"project": "infra", "version": "1.0", "name": "1.1", "description": "d", "release_date": "2026-12-31"}))
	if !strings.Contains(txt, `"name": "1.1"`) || !strings.Contains(txt, "2026-12-31") {
		t.Fatalf("update_version: %s", txt)
	}
	m.refused("update_version", with(map[string]any{"project": "infra", "version": "1.1", "name": "2.0"}), "")
	m.refused("update_version", with(map[string]any{"project": "infra", "version": "1.1", "release_date": "завтра"}), "")

	m.ok("create_task", with(map[string]any{"project": "infra", "title": "В релизе", "fix_version": "1.1", "estimate": 2}))
	txt = m.ok("get_version", map[string]any{"project": "infra", "version": "1.1"})
	if !strings.Contains(txt, "В релизе") || !strings.Contains(txt, `"name": "1.1"`) {
		t.Fatalf("get_version: %s", txt)
	}
	m.refused("get_version", map[string]any{"project": "infra", "version": "9.9"}, "")

	m.ok("release_version", with(map[string]any{"project": "infra", "version": "1.1", "move_unfinished_to": "none"}))
	if txt = m.ok("unrelease_version", with(map[string]any{"project": "infra", "version": "1.1"})); !strings.Contains(txt, "1.1") {
		t.Fatalf("unrelease_version: %s", txt)
	}
	m.refused("unrelease_version", with(map[string]any{"project": "infra", "version": "1.1"}), "")

	// capacity в update_sprint
	m.ok("create_sprint", with(map[string]any{"name": "Альфа"}))
	if txt = m.ok("update_sprint", with(map[string]any{"sprint": "Альфа", "capacity": 21})); !strings.Contains(txt, `"capacity": 21`) {
		t.Fatalf("capacity: %s", txt)
	}
	m.refused("update_sprint", with(map[string]any{"sprint": "Альфа", "capacity": -1}), "")

	// ворклог: id в get_task, удалить можно только свою запись
	m.ok("log_work", with(map[string]any{"id": 1, "time": "1h"}))
	txt = m.ok("get_task", map[string]any{"id": 1, "verbose": true})
	id := regexp.MustCompile(`"worklog": \[\s*\{\s*"id": (\d+)`).FindStringSubmatch(txt)
	if id == nil {
		t.Fatalf("в get_task нет id записи ворклога: %s", txt)
	}
	m.refused("delete_worklog", map[string]any{"author": "claude-b", "id": json.Number(id[1])}, "")
	m.refused("delete_worklog", map[string]any{"author": "owner", "id": json.Number(id[1])}, "author")
	m.ok("delete_worklog", map[string]any{"author": "claude-a", "id": json.Number(id[1])})
	m.refused("delete_worklog", map[string]any{"author": "claude-a", "id": json.Number(id[1])}, "")

	// наблюдатели — в get_task
	m.ok("watch_task", with(map[string]any{"task": 1}))
	if txt = m.ok("get_task", map[string]any{"id": 1}); !strings.Contains(txt, `"watchers"`) || !strings.Contains(txt, "claude-a") {
		t.Fatalf("наблюдатели в get_task: %s", txt)
	}

	// фильтры: чужой не удалить
	m.ok("save_filter", with(map[string]any{"name": "мои", "jql": "project = infra"}))
	m.refused("delete_filter", map[string]any{"author": "claude-b", "filter": "мои"}, "")
	m.refused("delete_filter", map[string]any{"author": "claude-a", "filter": "нет такого"}, "")
	m.ok("delete_filter", map[string]any{"author": "claude-a", "filter": "мои"})
	m.refused("delete_filter", map[string]any{"author": "claude-a", "filter": "мои"}, "")

	// уведомления: пометка по ids и all, без выбора — отказ
	m.ok("watch_task", map[string]any{"author": "claude-b", "task": 1})
	m.ok("watch_task", map[string]any{"author": "claude-c", "task": 1})
	m.ok("add_comment", with(map[string]any{"id": 1, "text": "привет"}))
	txt = m.ok("my_notifications", map[string]any{"author": "claude-b"})
	nid := regexp.MustCompile(`"id": (\d+)`).FindStringSubmatch(txt)
	if nid == nil {
		t.Fatalf("уведомление не пришло: %s", txt)
	}
	m.refused("mark_notifications_read", map[string]any{"author": "claude-b"}, "")
	m.refused("mark_notifications_read", map[string]any{"author": "owner", "all": true}, "author")
	if txt = m.ok("mark_notifications_read", map[string]any{"author": "claude-b", "ids": []json.Number{json.Number(nid[1])}}); !strings.Contains(txt, `"unread": 0`) {
		t.Fatalf("ids: %s", txt)
	}
	if txt = m.ok("mark_notifications_read", map[string]any{"author": "claude-c", "all": true}); !strings.Contains(txt, `"unread": 0`) {
		t.Fatalf("all: %s", txt)
	}

	// if_updated_at и reason в update_task
	txt = m.ok("get_task", map[string]any{"id": 1, "verbose": true})
	seen := regexp.MustCompile(`"updated_at": "([^"]+)"`).FindStringSubmatch(txt)[1]
	m.ok("update_task", with(map[string]any{"id": 1, "estimate": 5, "if_updated_at": seen, "reason": "оценка агента"}))
	m.refused("update_task", with(map[string]any{"id": 1, "estimate": 8, "if_updated_at": seen}), "")
	if txt = m.ok("get_task", map[string]any{"id": 1, "verbose": true}); !strings.Contains(txt, "оценка агента") {
		t.Fatalf("reason не попал в журнал: %s", txt)
	}
}

func TestMCPProjectsAndLabels(t *testing.T) {
	m := newAdminMCP(t)
	w := func(kv map[string]any) map[string]any {
		kv["author"] = "claude-a"
		return kv
	}
	txt := m.ok("create_project", w(map[string]any{"key": "tools", "name": "Инструменты", "color": "#ff0000"}))
	if !strings.Contains(txt, `"key": "tools"`) || !strings.Contains(txt, "#ff0000") {
		t.Fatalf("create_project: %s", txt)
	}
	m.refused("create_project", w(map[string]any{"key": "tools"}), "")
	m.refused("create_project", w(map[string]any{"key": "плохой ключ"}), "")
	m.refused("create_project", w(map[string]any{"key": "x", "color": "красный"}), "")

	if txt = m.ok("update_project", w(map[string]any{"key": "tools", "name": "Тулзы"})); !strings.Contains(txt, "Тулзы") {
		t.Fatalf("update_project: %s", txt)
	}
	m.refused("update_project", w(map[string]any{"key": "нет"}), "")

	// DoR/DoD проекта
	txt = m.ok("set_project_checklists", w(map[string]any{"project": "tools", "cf_dod": map[string]any{"enabled": true, "mode": "warn"}}))
	if !strings.Contains(txt, `"warn"`) {
		t.Fatalf("set_project_checklists: %s", txt)
	}
	if txt = m.ok("get_workflow", map[string]any{"project": "tools"}); !strings.Contains(txt, `"warn"`) {
		t.Fatalf("get_workflow не видит настройку: %s", txt)
	}
	m.refused("set_project_checklists", w(map[string]any{"project": "tools", "cf_dod": map[string]any{"enabled": true, "mode": "строго"}}), "")

	// бэклог на доске
	if txt = m.ok("get_board_settings", map[string]any{"project": "tools"}); !strings.Contains(txt, `"show_backlog": true`) {
		t.Fatalf("get_board_settings: %s", txt)
	}
	if txt = m.ok("set_board_settings", w(map[string]any{"project": "tools", "show_backlog": false})); !strings.Contains(txt, `"show_backlog": false`) {
		t.Fatalf("set_board_settings: %s", txt)
	}
	m.refused("set_board_settings", w(map[string]any{"project": "tools"}), "")
	m.refused("get_board_settings", map[string]any{"project": "нет"}, "")

	// архив: с открытыми задачами без confirm — отказ, в архиве только чтение
	m.ok("create_task", w(map[string]any{"project": "tools", "title": "открытая"}))
	m.refused("archive_project", w(map[string]any{"key": "tools"}), "")
	if txt = m.ok("archive_project", w(map[string]any{"key": "tools", "confirm": true})); !strings.Contains(txt, "archived") {
		t.Fatalf("archive_project: %s", txt)
	}
	m.refused("create_task", w(map[string]any{"project": "tools", "title": "в архиве"}), "")
	m.refused("set_board_settings", w(map[string]any{"project": "tools", "show_backlog": true}), "")
	m.refused("set_project_checklists", w(map[string]any{"project": "tools", "cf_dod": map[string]any{"enabled": false, "mode": "none"}}), "")
	m.refused("update_project", w(map[string]any{"key": "tools", "prefix": "NEW"}), "")
	m.ok("unarchive_project", w(map[string]any{"key": "tools"}))
	m.ok("create_task", w(map[string]any{"project": "tools", "title": "снова можно"}))

	// метки
	txt = m.ok("create_label", w(map[string]any{"key": "ui", "name": "UI", "color": "#00ff00", "description": "интерфейс"}))
	if !strings.Contains(txt, "#00ff00") || !strings.Contains(txt, "интерфейс") {
		t.Fatalf("create_label: %s", txt)
	}
	m.refused("create_label", w(map[string]any{"key": "ui"}), "")
	m.refused("create_label", w(map[string]any{"key": "bad", "color": "зелёный"}), "")
	if txt = m.ok("update_label", w(map[string]any{"key": "ui", "color": "#0000ff", "description": "экраны"})); !strings.Contains(txt, "#0000ff") || !strings.Contains(txt, "экраны") {
		t.Fatalf("update_label: %s", txt)
	}
	m.refused("update_label", w(map[string]any{"key": "нет", "name": "x"}), "")
	if txt = m.ok("list_labels", nil); !strings.Contains(txt, "экраны") {
		t.Fatalf("list_labels: %s", txt)
	}

	// журнал настроек видит всё это
	if txt = m.ok("get_audit", map[string]any{"limit": 100}); !strings.Contains(txt, "tools") || !strings.Contains(txt, "claude-a") {
		t.Fatalf("get_audit: %s", txt)
	}
}

func TestMCPWorkflows(t *testing.T) {
	m := newAdminMCP(t)
	w := func(kv map[string]any) map[string]any {
		kv["author"] = "claude-a"
		return kv
	}
	flow := func(extra ...map[string]any) map[string]any {
		return map[string]any{
			"name": "Строгий",
			"statuses": []map[string]any{
				{"key": "new", "label": "Новая", "category": "backlog"},
				{"key": "doing", "label": "Делаем", "category": "active"},
				{"key": "review", "label": "Ревью", "category": "waiting"},
				{"key": "shipped", "label": "Выкачено", "category": "done"},
			},
			"transitions": []map[string]string{{"from": "new", "to": "doing"}, {"from": "doing", "to": "review"},
				{"from": "review", "to": "doing"}, {"from": "review", "to": "shipped"}},
		}
	}
	txt := m.ok("create_workflow", w(flow()))
	id := regexp.MustCompile(`"id": (\d+)`).FindStringSubmatch(txt)[1]
	m.refused("create_workflow", w(map[string]any{"name": ""}), "")
	bad := flow()
	bad["transitions"] = []map[string]string{{"from": "new", "to": "нигде"}}
	m.refused("create_workflow", w(bad), "")
	if txt = m.ok("create_workflow", w(map[string]any{"name": "Копия", "copy_from": json.Number(id)})); !strings.Contains(txt, "review") {
		t.Fatalf("copy_from: %s", txt)
	}
	if txt = m.ok("list_workflows", nil); !strings.Contains(txt, "Строгий") || !strings.Contains(txt, "Копия") {
		t.Fatalf("list_workflows: %s", txt)
	}

	m.ok("create_project", w(map[string]any{"key": "strict", "workflow_id": json.Number(id)}))
	m.ok("create_task", w(map[string]any{"project": "strict", "title": "A"}))
	m.ok("update_task", w(map[string]any{"id": 1, "status": "doing"}))
	m.ok("update_task", w(map[string]any{"id": 1, "status": "review"}))
	if txt = m.ok("list_workflows", map[string]any{"id": json.Number(id)}); !strings.Contains(txt, `"counts"`) || !strings.Contains(txt, `"review": 1`) {
		t.Fatalf("list_workflows id: %s", txt)
	}

	// сохранение: по умолчанию только план
	drop := flow()
	drop["statuses"] = drop["statuses"].([]map[string]any)[:2]
	drop["statuses"] = append(drop["statuses"].([]map[string]any), map[string]any{"key": "shipped", "label": "Выкачено", "category": "done"})
	drop["transitions"] = []map[string]string{{"from": "new", "to": "doing"}, {"from": "doing", "to": "shipped"}}
	drop["id"] = json.Number(id)
	// убираем review с карточкой без mapping: план показывает обязательный выбор, применение — отказ с планом
	if txt = m.ok("save_workflow", w(copyMap(drop))); !strings.Contains(txt, `"required": true`) || !strings.Contains(txt, `"applied": false`) {
		t.Fatalf("план без mapping: %s", txt)
	}
	noMap := copyMap(drop)
	noMap["dry_run"] = false
	txt = m.refused("save_workflow", w(noMap), "moves 1 issues")
	if !strings.Contains(txt, `"plan"`) || !strings.Contains(txt, `"required": true`) {
		t.Fatalf("отказ без плана: %s", txt)
	}
	// dry_run (по умолчанию) с mapping — план, карточка на месте
	withMap := copyMap(drop)
	withMap["mapping"] = map[string]string{"review": "doing"}
	if txt = m.ok("save_workflow", w(copyMap(withMap))); !strings.Contains(txt, `"applied": false`) || !strings.Contains(txt, `"count": 1`) {
		t.Fatalf("план: %s", txt)
	}
	if txt = m.ok("get_task", map[string]any{"id": 1}); !strings.Contains(txt, `"status": "review"`) {
		t.Fatalf("dry_run сдвинул карточку: %s", txt)
	}
	// применение с переносом карточек агенту не отдано
	apply := copyMap(withMap)
	apply["dry_run"] = false
	txt = m.refused("save_workflow", w(apply), "moves 1 issues")
	if !strings.Contains(txt, `"plan"`) {
		t.Fatalf("отказ без плана: %s", txt)
	}
	if txt = m.ok("get_task", map[string]any{"id": 1}); !strings.Contains(txt, `"status": "review"`) {
		t.Fatalf("применилось вопреки отказу: %s", txt)
	}
	// переименование без переноса применяется
	rename := flow()
	rename["id"] = json.Number(id)
	rename["name"] = "Строгий 2"
	rename["dry_run"] = false
	if txt = m.ok("save_workflow", w(rename)); !strings.Contains(txt, `"applied": true`) {
		t.Fatalf("применение без переноса: %s", txt)
	}
	m.refused("save_workflow", w(map[string]any{"id": 9999, "name": "x", "statuses": []map[string]any{{"key": "a", "label": "A", "category": "backlog"}}}), "")

	// проект на другой процесс: план, потом отказ в применении с переносом
	txt = m.ok("create_workflow", w(map[string]any{"name": "Другой", "statuses": []map[string]any{
		{"key": "todo", "label": "К работе", "category": "backlog"}, {"key": "wip", "label": "В работе", "category": "active"},
		{"key": "fin", "label": "Готово", "category": "done"}}}))
	other := regexp.MustCompile(`"id": (\d+)`).FindStringSubmatch(txt)[1]
	args := map[string]any{"project": "strict", "workflow_id": json.Number(other), "mapping": map[string]string{"new": "todo", "doing": "wip", "review": "wip", "shipped": "fin"}}
	if txt = m.ok("set_project_workflow", w(copyMap(args))); !strings.Contains(txt, `"applied": false`) || !strings.Contains(txt, `"count": 1`) {
		t.Fatalf("set_project_workflow план: %s", txt)
	}
	apply = copyMap(args)
	apply["dry_run"] = false
	m.refused("set_project_workflow", w(apply), "moves 1 issues")
	m.refused("set_project_workflow", w(map[string]any{"project": "strict", "workflow_id": json.Number(other), "dry_run": false}), "moves 1 issues")
	m.refused("set_project_workflow", w(map[string]any{"project": "нет", "workflow_id": json.Number(other)}), "")

	// смена категории при том же ключе — тоже переезд
	recat := flow()
	recat["id"] = json.Number(id)
	recat["dry_run"] = false
	recat["statuses"].([]map[string]any)[2]["category"] = "done"
	m.refused("save_workflow", w(recat), "moves 1 issues")
	same := flow()
	same["name"] = "Та же форма"
	same["statuses"].([]map[string]any)[2]["category"] = "done"
	txt = m.ok("create_workflow", w(same))
	sameID := regexp.MustCompile(`"id": (\d+)`).FindStringSubmatch(txt)[1]
	m.refused("set_project_workflow", w(map[string]any{"project": "strict", "workflow_id": json.Number(sameID), "dry_run": false}), "moves 1 issues")
	if txt = m.ok("get_task", map[string]any{"id": 1}); !strings.Contains(txt, `"status": "review"`) {
		t.Fatalf("карточка уехала: %s", txt)
	}
	if txt = m.ok("get_workflow", map[string]any{"project": "strict"}); !strings.Contains(txt, "Строгий 2") {
		t.Fatalf("процесс проекта изменился: %s", txt)
	}
}

func TestMCPSetProjectWorkflowApplyWithoutMoves(t *testing.T) {
	m := newAdminMCP(t)
	wf := m.ok("create_workflow", map[string]any{"author": "claude-a", "name": "Два", "statuses": []map[string]any{
		{"key": "todo", "label": "К работе", "category": "backlog"}, {"key": "fin", "label": "Готово", "category": "done"}}})
	id := regexp.MustCompile(`"id": (\d+)`).FindStringSubmatch(wf)[1]
	m.ok("create_project", map[string]any{"author": "claude-a", "key": "empty"})
	txt := m.ok("set_project_workflow", map[string]any{"author": "claude-a", "project": "empty", "workflow_id": json.Number(id), "dry_run": false})
	if !strings.Contains(txt, `"applied": true`) {
		t.Fatalf("применение пустого проекта: %s", txt)
	}
	if txt = m.ok("get_workflow", map[string]any{"project": "empty"}); !strings.Contains(txt, "Два") {
		t.Fatalf("процесс не сменился: %s", txt)
	}
}

func TestMCPAdminToolsListed(t *testing.T) {
	srv := newTestServer(t)
	tools := mcpCall(t, srv, "tools/list", map[string]any{})["tools"].([]any)
	have := map[string]bool{}
	for _, x := range tools {
		have[x.(map[string]any)["name"].(string)] = true
	}
	for _, n := range strings.Fields(`get_version update_version unrelease_version delete_worklog delete_filter mark_notifications_read
		create_project update_project archive_project unarchive_project set_project_checklists get_board_settings set_board_settings
		create_label update_label get_audit list_workflows create_workflow save_workflow set_project_workflow
		get_meta get_fields jql_suggest command_suggest get_summary`) {
		if !have[n] {
			t.Errorf("нет инструмента %s", n)
		}
	}
	// Не отдаётся агентам.
	for _, n := range strings.Fields(`delete_version delete_project delete_workflow delete_label merge_labels backup`) {
		if have[n] {
			t.Errorf("инструмент %s не должен быть в MCP", n)
		}
	}
}

func copyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

func TestMCPReferenceTools(t *testing.T) {
	m := newAdminMCP(t)
	m.ok("create_task", map[string]any{"author": "claude-a", "project": "infra", "title": "Раз", "estimate": 3})
	if txt := m.ok("get_meta", nil); !strings.Contains(txt, "link_types") || !strings.Contains(txt, `"points"`) || !strings.Contains(txt, "infra") {
		t.Fatalf("get_meta: %s", txt)
	}
	if txt := m.ok("get_fields", nil); !strings.Contains(txt, `"fields"`) || !strings.Contains(txt, `"jql": "status"`) {
		t.Fatalf("get_fields: %s", txt)
	}
	if txt := m.ok("jql_suggest", map[string]any{"q": "sta"}); !strings.Contains(txt, "status") {
		t.Fatalf("jql_suggest: %s", txt)
	}
	if txt := m.ok("command_suggest", map[string]any{"q": "spr"}); !strings.Contains(txt, "sprint") {
		t.Fatalf("command_suggest: %s", txt)
	}
	m.refused("jql_suggest", map[string]any{"q": "x", "pos": -1}, "")
	m.refused("command_suggest", map[string]any{"q": "x", "pos": -1}, "")
	if txt := m.ok("get_summary", nil); !strings.Contains(txt, "open_tasks") || !strings.Contains(txt, `"remaining_points": 3`) {
		t.Fatalf("get_summary: %s", txt)
	}
}

// Без author (и с owner) ни один изменяющий инструмент не отрабатывает.
func TestMCPAdminToolsNeedAuthor(t *testing.T) {
	m := newAdminMCP(t)
	m.ok("create_version", map[string]any{"author": "claude-a", "project": "infra", "name": "1.0"})
	calls := map[string]map[string]any{
		"update_version":          {"version": "1.0", "project": "infra"},
		"unrelease_version":       {"version": "1.0", "project": "infra"},
		"delete_worklog":          {"id": 1},
		"delete_filter":           {"filter": "x"},
		"mark_notifications_read": {"all": true},
		"create_project":          {"key": "zzz"},
		"update_project":          {"key": "infra", "name": "x"},
		"archive_project":         {"key": "infra", "confirm": true},
		"unarchive_project":       {"key": "infra"},
		"set_project_checklists":  {"project": "infra", "cf_dod": map[string]any{"enabled": true, "mode": "warn"}},
		"set_board_settings":      {"project": "infra", "show_backlog": false},
		"create_label":            {"key": "zzz"},
		"update_label":            {"key": "zzz", "name": "x"},
		"create_workflow":         {"name": "x"},
		"save_workflow":           {"id": 1, "name": "x", "statuses": []map[string]any{{"key": "a", "label": "A", "category": "backlog"}}},
		"set_project_workflow":    {"project": "infra", "workflow_id": 1},
	}
	for name, args := range calls {
		for _, a := range []string{"", "owner", "владелец"} {
			args = copyMap(args)
			args["author"] = a
			if txt, bad := m.tool(name, args); !bad || !strings.Contains(txt, "author") {
				t.Errorf("%s с author %q: %v %s", name, a, bad, txt)
			}
		}
	}
	// архивный/чужой проект не пострадал
	if txt := m.ok("list_projects", nil); !strings.Contains(txt, "infra") || strings.Contains(txt, "zzz") {
		t.Fatalf("после отказов: %s", txt)
	}
}

// Не-администратор: все настройки закрыты так же, как в REST.
func TestMCPAdminToolsRequireAdmin(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateVersion(context.Background(), "infra", store.VersionInput{Name: store.Ptr("1.0"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	s := doskamcp.NewMCPServer(st)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			return next(context.WithValue(ctx, store.PrincipalKey{}, &store.Principal{UserID: 7, Name: "ed", Roles: map[string]string{"infra": store.RoleEditor}}), method, req)
		}
	})
	ct, stt := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := s.Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	calls := map[string]map[string]any{
		"create_project":         {"key": "zzz"},
		"update_project":         {"key": "infra", "name": "x"},
		"archive_project":        {"key": "infra", "confirm": true},
		"unarchive_project":      {"key": "infra"},
		"set_project_checklists": {"project": "infra", "cf_dod": map[string]any{"enabled": true, "mode": "warn"}},
		"set_board_settings":     {"project": "infra", "show_backlog": false},
		"create_label":           {"key": "zzz"},
		"update_label":           {"key": "zzz", "name": "x"},
		"create_workflow":        {"name": "x"},
		"save_workflow":          {"id": 1, "name": "x", "statuses": []map[string]any{{"key": "a", "label": "A", "category": "backlog"}}},
		"set_project_workflow":   {"project": "infra", "workflow_id": 1},
		"update_version":         {"version": "1.0", "project": "infra", "name": "x"},
		"unrelease_version":      {"version": "1.0", "project": "infra"},
	}
	calls["get_audit"] = map[string]any{}
	for name, args := range calls {
		if name != "get_audit" {
			args["author"] = "claude-a"
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		txt := res.Content[0].(*mcp.TextContent).Text
		if !res.IsError || !strings.Contains(strings.ToLower(txt), "administrator") {
			t.Errorf("%s не-администратору: isError=%v %s", name, res.IsError, txt)
		}
	}
}
