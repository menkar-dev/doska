package mcp

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Невидимость чужого проекта в MCP под участником. Всё, что принадлежит проекту zqhid, помечено «zq»
// (ключ ZQH-…, заголовки, метка, исполнитель, комментарии, вложение, версия). Участник infra не должен
// увидеть ни одной метки, а каждый его ответ обязан совпасть с ответом в мире, где zqhid нет вовсе:
// так ловятся и счётчики, и разница «нет такой задачи» / «задача есть, но чужая».
const zqMark = "zq"

type invTool func(name string, args map[string]any) (string, bool)

func invConnect(t *testing.T, st *store.Store, p *store.Principal) invTool {
	t.Helper()
	s := NewMCPServer(st, service.New(st))
	if p != nil {
		s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				return next(context.WithValue(ctx, store.PrincipalKey{}, p), method, req)
			}
		})
	}
	ct, stt := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := s.Connect(ctx, stt, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return func(name string, args map[string]any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}
}

type invWorld struct {
	admin, member invTool
}

// invSeed строит мир: проект infra (участник — редактор) и, при hidden, чужой zqhid, переплетённый
// с infra всем, чем можно: общий спринт и исполнитель, связь, родитель, наблюдатель, ворклог.
func invSeed(t *testing.T, hidden bool) invWorld {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if st.Files, err = store.NewFiles(t.TempDir(), 1<<20, time.Hour); err != nil {
		t.Fatal(err)
	}
	admin := invConnect(t, st, nil)
	ok := func(name string, args map[string]any) string {
		t.Helper()
		if args["author"] == nil {
			args["author"] = "seed"
		}
		txt, bad := admin(name, args)
		if bad {
			t.Fatalf("сид %s %v: %s", name, args, txt)
		}
		return txt
	}
	key := func(txt string) string {
		var r struct{ Key string }
		_ = json.Unmarshal([]byte(txt), &r)
		if r.Key == "" {
			t.Fatalf("нет ключа: %s", txt)
		}
		return r.Key
	}
	ok("create_project", map[string]any{"key": "infra"})
	// aside не виден участнику в обоих мирах: иначе без zqhid он видел бы всё, и фильтр не включался бы вовсе
	ok("create_project", map[string]any{"key": "aside"})
	ok("create_sprint", map[string]any{"name": "Shared", "goal": "g"})
	ok("create_version", map[string]any{"project": "infra", "name": "v1"})
	epic := key(ok("create_task", map[string]any{"project": "infra", "title": "infra epic", "type": "epic", "estimate": 5}))
	a := key(ok("create_task", map[string]any{"project": "infra", "title": "infra a", "assignee": "bob", "tags": []string{"common"},
		"create_labels": true, "estimate": 3, "sprint": "Shared", "fix_version": "v1", "parent": epic}))
	b := key(ok("create_task", map[string]any{"project": "infra", "title": "infra b", "assignee": "bob", "estimate": 2, "sprint": "Shared"}))
	ok("watch_task", map[string]any{"task": a, "author": "bob"})
	ok("watch_task", map[string]any{"task": a, "author": "alice"})
	ok("add_comment", map[string]any{"id": a, "text": "infra comment"})
	ok("log_work", map[string]any{"id": a, "hours": 1.5})
	ok("update_task", map[string]any{"id": b, "status": "in_progress"})
	ok("save_filter", map[string]any{"name": "mixed", "jql": "status in (in_progress, todo)"})
	if hidden {
		var wf struct{ ID int64 }
		_ = json.Unmarshal([]byte(ok("create_workflow", map[string]any{"name": "zq-flow", "statuses": []map[string]any{
			{"key": "zqtodo", "label": "zq-todo", "category": "backlog"}, {"key": "zqstate", "label": "zq-state", "category": "active"},
			{"key": "zqdone", "label": "zq-done", "category": "done"}}})), &wf)
		ok("create_project", map[string]any{"key": "zqhid", "prefix": "ZQH", "name": "zq-project", "workflow_id": wf.ID})
		ok("create_version", map[string]any{"project": "zqhid", "name": "zqver"})
		hEpic := key(ok("create_task", map[string]any{"project": "zqhid", "title": "zq-epic", "type": "epic", "estimate": 8}))
		h := key(ok("create_task", map[string]any{"project": "zqhid", "title": "zq-ghost-title", "description": "zq-ghost-desc",
			"assignee": "bob", "tags": []string{"zqlabel", "common"}, "create_labels": true, "estimate": 13, "sprint": "Shared",
			"fix_version": "zqver", "parent": hEpic, "due": "2027-01-01"}))
		ok("create_task", map[string]any{"project": "zqhid", "title": "zq-ghost-own", "assignee": "zqghost", "estimate": 8})
		// чужой ребёнок у видимого эпика и блокер видимой задачи
		ok("create_task", map[string]any{"project": "zqhid", "title": "zq-child", "assignee": "bob", "estimate": 5, "parent": epic})
		ok("update_task", map[string]any{"id": h, "status": "zqstate"})
		ok("link_tasks", map[string]any{"from": b, "to": h, "type": "blocked_by"})
		ok("watch_task", map[string]any{"task": h, "author": "bob"})
		ok("watch_task", map[string]any{"task": h, "author": "alice"})
		ok("add_comment", map[string]any{"id": h, "text": "zq-ghost-comment @bob"})
		ok("log_work", map[string]any{"id": h, "hours": 2.5, "comment": "zq-work"})
		ok("attach_file", map[string]any{"task": h, "name": "zq-ghost.txt", "text": "zq"})
		ok("save_filter", map[string]any{"name": "zq-filter", "jql": "project = zqhid"})
		ok("save_filter", map[string]any{"name": "zq-status", "jql": "status = zqstate OR type = bug"})
		ok("save_filter", map[string]any{"name": "mixed", "jql": "status in (zqtodo, in_progress, zqstate, todo, zqdone)"})
	}
	member := invConnect(t, st, &store.Principal{UserID: 7, Name: "alice", Roles: map[string]string{"infra": store.RoleEditor}})
	return invWorld{admin: admin, member: member}
}

var invTimeRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}([T ][0-9:.]+(Z|[+-]\d{2}:?\d{2})?)?`)

// invNorm приводит ответ к виду, где различие миров — только содержательное: без времён (у задач
// infra они сдвигаются, когда к ним цепляется чужое) и без порядка (сортировка по updated), а пустая
// ссылка на скрытую задачу ({"hidden":true}) — по замыслу видна (README, «Невидимое не существует»).
func invNorm(s string) string {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return invTimeRe.ReplaceAllString(s, "T")
	}
	b, _ := json.Marshal(invWalk(v))
	return string(b)
}

func invWalk(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range x {
			if k == "partial" || strings.HasSuffix(k, "_at") || strings.HasPrefix(k, "age") || k == "updated" || k == "created" {
				continue
			}
			out[k] = invWalk(val)
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		var keys []string
		for _, e := range x {
			if m, ok := e.(map[string]any); ok && m["hidden"] == true {
				continue
			}
			n := invWalk(e)
			out = append(out, n)
			b, _ := json.Marshal(n)
			keys = append(keys, string(b))
		}
		sort.Sort(byKey{out, keys})
		return out
	case string:
		return invTimeRe.ReplaceAllString(x, "T")
	}
	return v
}

type byKey struct {
	v []any
	k []string
}

func (b byKey) Len() int           { return len(b.v) }
func (b byKey) Less(i, j int) bool { return b.k[i] < b.k[j] }
func (b byKey) Swap(i, j int)      { b.v[i], b.v[j] = b.v[j], b.v[i]; b.k[i], b.k[j] = b.k[j], b.k[i] }

// invCall — вызов участника: без ссылок на zqhid в аргументах ответ не должен нести метку.
type invCall struct {
	tool string
	args map[string]any
	// echo — в аргументах есть ссылка на чужое (ключ, имя): метку может вернуть эхо, проверяем только равенство миров
	echo bool
	// design — различие миров задумано (README, «Невидимое не существует»): проверяется только метка
	design bool
	// bait — администратор в этом ответе чужое видит: без этого проверка участника ничего бы не доказала
	bait bool
}

func invCalls() []invCall {
	c := func(tool string, args map[string]any) invCall { return invCall{tool: tool, args: args} }
	e := func(tool string, args map[string]any) invCall { return invCall{tool: tool, args: args, echo: true} }
	b := func(tool string, args map[string]any) invCall { return invCall{tool: tool, args: args, bait: true} }
	m := func(kv ...any) map[string]any {
		out := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	out := []invCall{
		b("list_tasks", m()),
		c("list_tasks", m("include_done", true, "include_archived", true, "include_archived_projects", true)),
		c("list_tasks", m("assignee", "bob")),
		c("list_tasks", m("tag", "common")),
		c("list_tasks", m("sprint", "Shared")),
		// по замыслу: видимая задача, заблокированная невидимой, заблокирована (связь — пустая ссылка hidden)
		{tool: "list_tasks", args: m("blocked", true), design: true},
		c("list_tasks", m("backlog", true)),
		c("list_tasks", m("parent", "INF-1")),
		e("list_tasks", m("q", "zq")),
		e("list_tasks", m("project", "zqhid")),
		e("list_tasks", m("tag", "zqlabel")),
		e("list_tasks", m("assignee", "zqghost")),
		e("list_tasks", m("fix_version", "zqver")),
		e("list_tasks", m("parent", "ZQH-1")),
		e("list_tasks", m("status", "zqstate")),
		c("get_task", m("id", "INF-1", "verbose", true)),
		c("get_task", m("id", "INF-2", "verbose", true)),
		c("get_task", m("id", "INF-3", "verbose", true)),
		c("get_task", m("id", "INF-3", "fields", []string{"relations", "open_blockers", "blocked_by_open", "warnings", "subtasks_summary"})),
		c("get_task", m("id", "INF-1", "fields", []string{"subtasks_summary", "relations"})),
		e("get_task", m("id", "ZQH-2")),
		e("get_task", m("id", "ZQH-2", "verbose", true)),
		c("list_projects", m()),
		b("list_statuses", m()),
		b("list_labels", m()),
		c("get_workflow", m("project", "infra")),
		e("get_workflow", m("project", "zqhid")),
		e("list_statuses", m("project", "zqhid")),
		c("get_roadmap", m("project", "infra", "closed", true)),
		e("get_roadmap", m("project", "zqhid")),
		b("project_activity", m()),
		c("project_activity", m("author", "seed", "limit", 200)),
		e("project_activity", m("project", "zqhid")),
		b("my_notifications", m("author", "bob", "all", true)),
		b("my_notifications", m("author", "alice", "all", true)),
		c("my_notifications", m("author", "seed", "all", true)),
		b("search_tasks", m("jql", "priority = P2")),
		c("search_tasks", m("jql", "assignee = bob")),
		c("search_tasks", m("jql", "label = common")),
		c("search_tasks", m("jql", "sprint = Shared")),
		c("search_tasks", m("jql", "text ~ ghost")),
		c("search_tasks", m("jql", "issue in linkedIssues(INF-3)")),
		e("search_tasks", m("jql", "project = zqhid")),
		e("search_tasks", m("jql", "project = ZQH")),
		c("search_tasks", m("jql", "project = nope")),
		c("search_tasks", m("jql", "fixVersion = 2")),
		c("search_tasks", m("jql", "parent = 5")),
		e("search_tasks", m("jql", "label = zqlabel")),
		e("search_tasks", m("jql", "assignee = zqghost")),
		e("search_tasks", m("jql", "key = ZQH-2")),
		e("search_tasks", m("jql", "parent = ZQH-1")),
		b("list_filters", m()),
		e("search_tasks", m("filter", "zq-filter")),
		b("search_tasks", m("filter", "1")),
		c("search_tasks", m("filter", "2")),
		c("search_tasks", m("filter", "3")),
		c("list_versions", m("project", "infra", "released", true)),
		e("list_versions", m("project", "zqhid", "released", true)),
		c("get_version", m("version", "v1", "project", "infra")),
		c("get_version", m("version", "2", "project", "infra")),
		c("get_version", m("version", "2")),
		e("get_version", m("version", "nope", "project", "zqhid")),
		e("get_version", m("version", "zqver", "project", "zqhid")),
		c("list_sprints", m("closed", true)),
		b("get_sprint", m("sprint", "Shared")),
		b("get_status", m()),
		c("get_status", m("label", "common")),
		e("get_status", m("project", "zqhid")),
		b("get_dashboard", m("assignee", "bob")),
		c("get_dashboard", m()),
		e("get_dashboard", m("assignee", "zqghost")),
		c("get_report", m("kind", "burndown", "sprint", "Shared")),
		c("get_report", m("kind", "velocity")),
		c("get_report", m("kind", "flow", "unit", "points")),
		c("get_report", m("kind", "flow", "project", "infra")),
		c("get_report", m("kind", "releases", "project", "infra")),
		e("get_report", m("kind", "releases", "project", "zqhid")),
		e("get_report", m("kind", "flow", "project", "zqhid")),
		e("get_report", m("kind", "burndown", "project", "zqhid")),
		c("get_board_settings", m("project", "infra")),
		e("get_board_settings", m("project", "zqhid")),
		b("list_workflows", m()),
		b("get_meta", m()),
		c("get_meta", m("include_archived", true)),
		c("get_fields", m()),
		c("get_summary", m()),
		c("get_summary", m("archived_projects", true)),
		c("jql_suggest", m("q", "")),
		c("jql_suggest", m("q", "project = ")),
		b("jql_suggest", m("q", "label = ")),
		b("jql_suggest", m("q", "assignee = ")),
		c("jql_suggest", m("q", "fixVersion = ")),
		c("jql_suggest", m("q", "sprint = ")),
		c("jql_suggest", m("q", "parent = ")),
		c("jql_suggest", m("q", "key = ")),
		b("jql_suggest", m("q", "status = ")),
		e("jql_suggest", m("q", "label = zq")),
		e("jql_suggest", m("q", "assignee = zq")),
		c("command_suggest", m("q", "")),
		b("command_suggest", m("q", "assignee ")),
		b("command_suggest", m("q", "tag ")),
		c("command_suggest", m("q", "state ")),
		c("command_suggest", m("q", "version ")),
		b("command_suggest", m("q", "parent ")),
		e("command_suggest", m("q", "tag zq")),
		// запись с несуществующей меткой отказывает без изменений; отказ перечисляет метки
		b("create_task", m("project", "infra", "title", "x", "tags", []string{"nope"}, "author", "dev")),
	}
	// перебор номеров: невидимое обязано отвечать так же, как несуществующее
	for i := 1; i <= 8; i++ {
		out = append(out, c("get_task", m("id", i, "verbose", true)))
	}
	for i := 1; i <= 3; i++ {
		out = append(out, c("get_attachment", m("id", i)), c("get_version", m("version", strconv.Itoa(i))),
			c("list_workflows", m("id", i)), c("get_sprint", m("sprint", strconv.Itoa(i))))
	}
	for i := 1; i <= 30; i++ {
		out = append(out, c("comment_history", m("id", i)))
	}
	return out
}

// Инструменты только для чтения, которым проверка не нужна или не применима.
var invSkip = map[string]string{
	"get_audit": "только администратору",
}

func TestMCPMemberSeesNothingOfForeignProject(t *testing.T) {
	hid, clean := invSeed(t, true), invSeed(t, false)
	covered := map[string]bool{}
	for _, c := range invCalls() {
		covered[c.tool] = true
		if c.bait {
			if txt, _ := hid.admin(c.tool, c.args); !strings.Contains(strings.ToLower(txt), zqMark) {
				t.Errorf("%s %v: администратор не видит чужого — приманка не сработала:\n%s", c.tool, c.args, invDiff(txt))
			}
		}
		got, gotBad := hid.member(c.tool, c.args)
		if !c.echo && strings.Contains(strings.ToLower(got), zqMark) {
			t.Errorf("%s %v: участнику видно чужое:\n%s", c.tool, c.args, got)
			continue
		}
		if c.design {
			continue
		}
		want, wantBad := clean.member(c.tool, c.args)
		if gotBad != wantBad || invNorm(got) != invNorm(want) {
			t.Errorf("%s %v: ответ зависит от чужого проекта:\nс ним:  %s\nбез него: %s", c.tool, c.args, invDiff(got), invDiff(want))
		}
	}
	// новый инструмент чтения обязан попасть в таблицу
	for _, name := range invReadTools(t) {
		if !covered[name] && invSkip[name] == "" {
			t.Errorf("инструмент чтения %s не проверен на невидимость чужого проекта", name)
		}
	}
}

func invDiff(s string) string {
	if len(s) > 1500 {
		return s[:1500] + "…"
	}
	return s
}

func invReadTools(t *testing.T) []string {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := NewMCPServer(st, service.New(st))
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
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tl := range res.Tools {
		if tl.Annotations != nil && tl.Annotations.ReadOnlyHint {
			out = append(out, tl.Name)
		}
	}
	sort.Strings(out)
	if len(out) < 10 {
		t.Fatalf("инструментов чтения подозрительно мало: %v", out)
	}
	return out
}

var invIDRe = regexp.MustCompile(`"(id|rank|comment_id)":\s*("[^"]*"|\d+)`)

// Метка, стоящая только на невидимых задачах, чужой проект и чужой статус в фильтре для записи — несуществующие: ответы обоих миров равны.
func TestMCPWriteDoesNotRevealForeignLabel(t *testing.T) {
	hid, clean := invSeed(t, true), invSeed(t, false)
	type m = map[string]any
	l := func(s ...string) []string { return s }
	for _, c := range []struct {
		tool string
		args m
		bad  bool
	}{
		// три шага: поставить с созданием, снять, поставить без него
		{"update_task", m{"id": "INF-3", "tags": l("zqlabel"), "create_labels": true}, true},
		{"update_task", m{"id": "INF-3", "tags": []string{}}, false},
		{"list_labels", m{}, false},
		{"update_task", m{"id": "INF-3", "tags": l("zqlabel")}, true},
		{"create_task", m{"project": "infra", "title": "x", "tags": l("zqlabel")}, true},
		{"create_task", m{"project": "infra", "title": "x", "tags": l(" #ZQLabel ", "zqnone")}, true},
		{"update_task", m{"id": "INF-3", "tags": l("zqlabel")}, true},
		{"bulk_update", m{"ids": l("INF-3"), "add_labels": l("zqlabel")}, true},
		{"bulk_update", m{"ids": l("INF-3"), "add_labels": l("zqlabel"), "dry_run": true}, true},
		{"apply_command", m{"ids": l("INF-3"), "command": "tag zqlabel"}, true},
		{"apply_command", m{"ids": l("INF-3"), "command": "tag zqlabel", "dry_run": true}, true},
		{"get_task", m{"id": "INF-3", "verbose": true}, false},
		{"get_task", m{"id": "INF-4"}, true},
		{"list_labels", m{}, false},
		{"create_task", m{"project": "infra", "title": "x", "tags": l("zqlabel"), "create_labels": true}, true},
		{"bulk_update", m{"ids": l("INF-3"), "add_labels": l("zqlabel"), "create_labels": true, "dry_run": true}, true},
		{"bulk_update", m{"ids": l("INF-3"), "add_labels": l("zqlabel"), "create_labels": true}, true},
		{"apply_command", m{"ids": l("INF-3"), "command": "tag zqlabel", "create_labels": true}, true},
		{"create_task", m{"project": "infra", "title": "x", "tags": l("common"), "create_labels": true}, false},
		{"get_task", m{"id": "INF-3", "verbose": true}, false},
		{"update_project", m{"key": "zqhid", "name": "x"}, true},
		{"archive_project", m{"key": "zqhid", "confirm": true}, true},
		{"unarchive_project", m{"key": "zqhid"}, true},
		{"set_board_settings", m{"project": "zqhid", "show_backlog": true}, true},
		{"set_project_checklists", m{"project": "zqhid", "cf_dor": m{"enabled": true, "mode": "warn"}}, true},
		{"set_project_workflow", m{"project": "zqhid", "workflow_id": 1}, true},
		{"create_version", m{"project": "zqhid", "name": "x"}, true},
		{"update_version", m{"project": "zqhid", "version": "zqver", "name": "x"}, true},
		{"create_task", m{"project": "zqhid", "title": "x"}, true},
		{"update_task", m{"id": "INF-3", "project": "zqhid"}, true},
		{"bulk_update", m{"ids": l("INF-3"), "project": "zqhid", "dry_run": true}, true},
		{"save_filter", m{"name": "own", "jql": "status = zqstate"}, true},
		{"save_filter", m{"name": "own", "jql": `status = "zq-state"`}, true},
		{"save_filter", m{"name": "own", "jql": "status = in_progress"}, false},
	} {
		if c.tool != "get_task" && c.tool != "list_labels" {
			c.args["author"] = "claude-t"
		}
		got, gotBad := hid.member(c.tool, c.args)
		want, wantBad := clean.member(c.tool, c.args)
		norm := func(s string) string { return invNorm(invIDRe.ReplaceAllString(s, `"$1":0`)) }
		if gotBad != wantBad || norm(got) != norm(want) {
			t.Errorf("%s %v: ответ выдаёт чужое:\nс ним:  %s\nбез него: %s", c.tool, c.args, invDiff(got), invDiff(want))
		}
		if wantBad != c.bad {
			t.Errorf("%s %v: отказ=%v, ждали %v: %s", c.tool, c.args, wantBad, c.bad, invDiff(want))
		}
	}
	if txt, bad := hid.admin("update_task", map[string]any{"id": "INF-2", "tags": l("zqlabel"), "author": "seed"}); bad {
		t.Errorf("общий токен: %s", txt)
	}
}
