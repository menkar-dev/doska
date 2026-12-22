package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Права записи по схемам: агент по личному токену пишет по своей роли в проекте и в REST, и в MCP. Ожидание
// выводится из схемы посева: право есть — запись проходит, роли в проекте нет — 404, права нет — 403.
// Имена и пароли выдуманные.

// agentWithRole — агент с личным токеном и ролью role в infra ("" — не участник).
func agentWithRole(t *testing.T, srv *httptest.Server, admin *sess, name, role string) (token string, id int64) {
	t.Helper()
	if code, out := asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "seed " + name, "project": "infra", "author": name}); code != 201 {
		t.Fatalf("агент %s: %d %s", name, code, out)
	}
	u := userByAuthor(t, admin, name)
	admin.want(t, "PUT", "/api/v1/projects/infra/access/members",
		map[string]any{"subject_kind": "user", "subject": fmt.Sprint(u.ID), "role": role}, 200)
	return issueToken(t, admin, u.ID).Token, u.ID
}

func seededGrants(t *testing.T, admin *sess) map[string][]string {
	t.Helper()
	var page struct{ Items []*service.SchemeDTO }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/permission-schemes", nil, 200), &page)
	for _, s := range page.Items {
		if s.Default {
			return s.Grants
		}
	}
	t.Fatal("нет схемы по умолчанию")
	return nil
}

// mcpTool — вызов инструмента по токену: ok, текст результата.
func mcpTool(t *testing.T, srv *httptest.Server, token, name string, args map[string]any) (bool, string) {
	t.Helper()
	code, out := withToken(t, srv, token, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args}})
	if code != 200 {
		return false, string(out)
	}
	var r struct {
		Result *struct {
			IsError bool `json:"isError"`
			Content []struct{ Text string }
		}
		Error *struct{ Message string }
	}
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("%s: %v %s", name, err, out)
	}
	if r.Error != nil {
		return false, r.Error.Message
	}
	text := ""
	if len(r.Result.Content) > 0 {
		text = r.Result.Content[0].Text
	}
	return !r.Result.IsError, text
}

func TestWriteMatrixByRole(t *testing.T) {
	srv, st := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	grants := seededGrants(t, admin)
	ctx := context.Background()
	fixture := func() int64 {
		tk, err := st.Create(ctx, store.NewTask{Title: "fixture", Project: "infra", Author: "claude-a"})
		if err != nil {
			t.Fatal(err)
		}
		return tk.ID
	}

	type op struct {
		perm string
		rest func(token string, id int64) int
		mcp  func(token string, id int64) (bool, string)
	}
	ops := []op{
		{"create",
			func(tok string, _ int64) int {
				c, _ := withToken(t, srv, tok, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra"})
				return c
			},
			func(tok string, _ int64) (bool, string) {
				return mcpTool(t, srv, tok, "create_task", map[string]any{"title": "x", "project": "infra"})
			}},
		{"edit",
			func(tok string, id int64) int {
				c, _ := withToken(t, srv, tok, "PATCH", fmt.Sprintf("/api/tasks/%d", id), map[string]any{"title": "y"})
				return c
			},
			func(tok string, id int64) (bool, string) {
				return mcpTool(t, srv, tok, "update_task", map[string]any{"id": id, "title": "y"})
			}},
		{"transition",
			func(tok string, id int64) int {
				c, _ := withToken(t, srv, tok, "PATCH", fmt.Sprintf("/api/tasks/%d", id), map[string]any{"status": "in_progress"})
				return c
			},
			func(tok string, id int64) (bool, string) {
				return mcpTool(t, srv, tok, "update_task", map[string]any{"id": id, "status": "in_progress"})
			}},
		{"comment",
			func(tok string, id int64) int {
				c, _ := withToken(t, srv, tok, "POST", fmt.Sprintf("/api/tasks/%d/comments", id), map[string]any{"text": "z"})
				return c
			},
			func(tok string, id int64) (bool, string) {
				return mcpTool(t, srv, tok, "add_comment", map[string]any{"id": id, "text": "z"})
			}},
		{"administer",
			func(tok string, _ int64) int {
				c, _ := withToken(t, srv, tok, "PATCH", "/api/projects/infra", map[string]any{"name": "Infra"})
				return c
			},
			func(tok string, _ int64) (bool, string) {
				return mcpTool(t, srv, tok, "update_project", map[string]any{"key": "infra", "name": "Infra"})
			}},
	}

	seen := map[string]int{}
	for _, role := range []string{"viewer", "developer", "administrator", ""} {
		name := "bot-" + role
		if role == "" {
			name = "bot-none"
		}
		tok, _ := agentWithRole(t, srv, admin, name, role)
		for _, o := range ops {
			want := "403"
			switch {
			case role == "":
				want = "404"
			case slices.Contains(grants[o.perm], role):
				want = "ok"
			}
			seen[want]++
			code := o.rest(tok, fixture())
			got := fmt.Sprint(code)
			if code < 300 {
				got = "ok"
			}
			if got != want {
				t.Errorf("REST %s × %s: %s, ждали %s", name, o.perm, got, want)
			}
			ok, text := o.mcp(tok, fixture())
			got = "ok"
			switch {
			case ok:
			case strings.HasPrefix(text, "forbidden"):
				got = "403"
			case strings.HasPrefix(text, "not found"):
				got = "404"
			default:
				got = text
			}
			if got != want {
				t.Errorf("MCP %s × %s: %s, ждали %s", name, o.perm, got, want)
			}
		}
	}
	if seen["ok"] == 0 || seen["403"] == 0 || seen["404"] == 0 {
		t.Errorf("матрица не покрывает исходы: %v", seen)
	}
}

// boardState — отпечаток данных доски: любая удавшаяся запись его меняет.
func boardState(t *testing.T, st *store.Store) string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT COUNT(*) FROM tasks`, `SELECT COALESCE(CAST(MAX(updated_at) AS TEXT), '') FROM tasks`, `SELECT COUNT(*) FROM entries`,
		`SELECT COUNT(*) FROM sprints`, `SELECT COUNT(*) FROM versions`, `SELECT COUNT(*) FROM labels`,
		`SELECT COUNT(*) FROM task_links`, `SELECT COUNT(*) FROM workflows`, `SELECT COALESCE(MAX(name), '') FROM projects`,
		`SELECT COUNT(*) FROM worklogs`, `SELECT COUNT(*) FROM watchers`,
	} {
		var v string
		if err := st.DB.QueryRow(q).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		out = append(out, v)
	}
	return strings.Join(out, "|")
}

// Читатель ничего не меняет ни одним пишущим инструментом из tools/list.
func TestViewerCannotWriteThroughAnyTool(t *testing.T) {
	srv, st := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	ctx := context.Background()
	a, err := st.Create(ctx, store.NewTask{Title: "a", Project: "infra", Author: "claude-a"})
	store.Must(t, err)
	b, err := st.Create(ctx, store.NewTask{Title: "b", Project: "infra", Author: "claude-a"})
	store.Must(t, err)
	tok, _ := agentWithRole(t, srv, admin, "bot-viewer", "viewer")

	code, out := withToken(t, srv, tok, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{}})
	if code != 200 {
		t.Fatalf("tools/list: %d %s", code, out)
	}
	var list struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct {
					Properties map[string]struct {
						Type any `json:"type"`
					}
					Required []string
				}
				Annotations *struct {
					ReadOnlyHint bool `json:"readOnlyHint"`
				}
			}
		}
	}
	store.Must(t, json.Unmarshal(out, &list))
	// Правдоподобные аргументы по схеме инструмента: чужие или пустые отсеялись бы проверкой схемы, а не правами.
	common := map[string]any{"id": a.ID, "issue": a.ID, "task": a.ID, "from": a.ID, "to": b.ID, "before": b.ID, "blocked_by": []int64{b.ID},
		"project": "infra", "key": "infra", "title": "x", "text": "x", "name": "x", "status": "in_progress",
		"type": "blocked_by", "hours": 1, "version": "1.0", "sprint": "S1", "ids": []int64{a.ID, b.ID},
		"add": []int64{a.ID}, "jql": "project = infra", "command": "state done", "confirm": true}
	byType := map[string]any{"string": "x", "integer": 1, "number": 1, "boolean": true, "array": []any{}, "object": map[string]any{}}
	fits := func(v any, typ string) bool {
		switch v.(type) {
		case string:
			return typ == "string"
		case bool:
			return typ == "boolean"
		case int64, int:
			return typ == "integer" || typ == "number" || typ == "string"
		case []int64:
			return typ == "array"
		}
		return true
	}
	argsFor := func(props map[string]struct {
		Type any `json:"type"`
	}, required []string) map[string]any {
		args := map[string]any{}
		for k, p := range props {
			typ, _ := p.Type.(string)
			if v, ok := common[k]; ok && (typ == "" || fits(v, typ)) {
				args[k] = v
			} else if slices.Contains(required, k) {
				args[k] = byType[typ]
			}
		}
		delete(args, "author")
		delete(args, "lang")
		return args
	}
	// Спринт и релиз есть: инструменты над ними доходят до прав, а не до «не найдено».
	asAgent(t, srv, "POST", "/api/sprints", map[string]any{"name": "S1", "author": "lead"})
	asAgent(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "author": "lead"})
	// Работа с номером 1 есть: удаление доходит до прав.
	if code, out := asAgent(t, srv, "POST", fmt.Sprintf("/api/v1/issues/%d/worklog", a.ID), map[string]any{"hours": 1, "author": "lead"}); code != 201 {
		t.Fatalf("списание: %d %s", code, out)
	}
	// Своё, а не данные проектов: фильтры и отметки уведомлений читателю доступны.
	personal := map[string]bool{"save_filter": true, "delete_filter": true, "mark_notifications_read": true, "my_notifications": true}
	before := boardState(t, st)
	writes := 0
	for _, tool := range list.Result.Tools {
		if tool.Annotations != nil && tool.Annotations.ReadOnlyHint || personal[tool.Name] {
			continue
		}
		writes++
		ok, text := mcpTool(t, srv, tok, tool.Name, argsFor(tool.InputSchema.Properties, tool.InputSchema.Required))
		// Отказ — по правам, а не по разбору аргументов: иначе проверка ничего бы не доказала.
		// Вложений в тестовом сервере нет (каталог не задан): удалять нечего.
		refused := strings.HasPrefix(text, "forbidden") || tool.Name == "delete_attachment" && strings.HasPrefix(text, "not found")
		if ok || !refused {
			t.Errorf("%s: ждали отказ по правам: ok=%v %s", tool.Name, ok, text)
		}
	}
	if writes < 10 {
		t.Fatalf("пишущих инструментов %d — список не тот", writes)
	}
	if after := boardState(t, st); after != before {
		t.Errorf("данные изменились: %s → %s", before, after)
	}
}

// Общий токен — прежние права: настройки проекта, спринты, релизы, чужая подпись агента.
func TestSharedTokenKeepsRights(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	for _, c := range []struct {
		method, path string
		body         map[string]any
	}{
		{"PATCH", "/api/projects/infra", map[string]any{"name": "Infra", "author": "lead"}},
		{"POST", "/api/sprints", map[string]any{"name": "S1", "author": "lead"}},
		{"POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "author": "lead"}},
		{"POST", "/api/tasks", map[string]any{"title": "t", "project": "infra", "author": "lead"}},
	} {
		if code, out := asAgent(t, srv, c.method, c.path, c.body); code >= 300 {
			t.Errorf("%s %s общим токеном: %d %s", c.method, c.path, code, out)
		}
	}
}

// Проект, заведённый после переноса прав, и агент, заведённый после него, пишут как раньше.
func TestNewProjectAndAgentKeepRights(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	if code, out := asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "author": "bot-old"}); code != 201 {
		t.Fatalf("старый агент: %d %s", code, out)
	}
	old := issueToken(t, admin, userByAuthor(t, admin, "bot-old").ID).Token
	admin.want(t, "POST", "/api/projects", map[string]any{"key": "fresh"}, 201)
	if code, out := asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "b", "project": "fresh", "author": "bot-new"}); code != 201 {
		t.Fatalf("новый агент: %d %s", code, out)
	}
	fresh := issueToken(t, admin, userByAuthor(t, admin, "bot-new").ID).Token
	for name, tok := range map[string]string{"старый агент": old, "новый агент": fresh} {
		for _, p := range []string{"infra", "fresh"} {
			if code, out := withToken(t, srv, tok, "POST", "/api/tasks", map[string]any{"title": "c", "project": p}); code != 201 {
				t.Errorf("%s в %s: %d %s", name, p, code, out)
			}
			if ok, text := mcpTool(t, srv, tok, "create_task", map[string]any{"title": "c", "project": p}); !ok {
				t.Errorf("%s в %s по MCP: %s", name, p, text)
			}
		}
	}
	var acc service.ProjectAccessDTO
	json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/fresh/access", nil, 200), &acc)
	roles := map[string]bool{}
	for _, m := range acc.Members {
		roles[m.Role] = true
	}
	if !roles["administrator"] || !roles["developer"] {
		t.Errorf("участники нового проекта: %+v", acc.Members)
	}
}
