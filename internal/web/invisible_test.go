package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Невидимость чужого проекта в REST и на страницах под участником — человеком (cookie) и агентом (личный токен). Всё проекта zqhid помечено «zq»
// (ключ ZQH-…, заголовки, метка, исполнитель, процесс, версия, вложение). Ответ участника не несёт метки и
// совпадает с ответом в мире, где zqhid нет вовсе: так ловятся и счётчики, и «есть, но чужое» против «нет».
// MCP под участником — internal/mcp/invisible_test.go.
const zqMark = "zq"

type zqWorld struct {
	admin, member *sess
	// carol — участница одного zqhid: ей не видно infra.
	carol *sess
	// readers — кто читает мир без права на zqhid.
	readers map[string]zqGet
	srv     *httptest.Server
	bot     string
}

type zqGet func(path string) (int, []byte)

func zqBySession(t *testing.T, s *sess) zqGet {
	return func(path string) (int, []byte) { return s.do(t, "GET", path, nil) }
}

func zqSeed(t *testing.T, hidden bool) zqWorld {
	t.Helper()
	// aside не виден участникам в обоих мирах: иначе без zqhid участник видел бы всё, и фильтр не включался бы вовсе.
	srv, st := usersServer(t, "infra", "aside")
	ctx := context.Background()
	var err error
	if st.Files, err = store.NewFiles(t.TempDir(), 1<<20, time.Hour); err != nil {
		t.Fatal(err)
	}
	call := func(name string, args map[string]any) string {
		t.Helper()
		if args["author"] == nil {
			args["author"] = "seed"
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		r, _ := http.NewRequest("POST", srv.URL+"/mcp", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-06-18")
		r.Header.Set("Authorization", "Bearer "+usersToken)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var env struct{ Result map[string]any }
		if json.Unmarshal(raw, &env) != nil || env.Result == nil {
			t.Fatalf("сид %s: %d %s", name, resp.StatusCode, raw)
		}
		txt, bad := toolText(t, env.Result)
		if bad {
			t.Fatalf("сид %s %v: %s", name, args, txt)
		}
		return txt
	}
	key := func(txt string) string {
		var r struct{ Key string }
		_ = json.Unmarshal([]byte(txt), &r)
		return r.Key
	}
	u, err := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetMember(ctx, "infra", u.ID, store.RoleEditor); err != nil {
		t.Fatal(err)
	}
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	watch := func(k string) {
		t.Helper()
		alice.want(t, "POST", "/api/v1/issues/"+k+"/watch", map[string]any{"watch": true}, 200)
	}

	owner := mustLogin(t, srv, "owner", "owner-password-1")
	call("create_sprint", map[string]any{"name": "Shared", "goal": "g"})
	call("create_version", map[string]any{"project": "infra", "name": "v1"})
	epic := key(call("create_task", map[string]any{"project": "infra", "title": "infra epic", "type": "epic", "estimate": 5}))
	a := key(call("create_task", map[string]any{"project": "infra", "title": "infra a", "assignee": "bob", "tags": []string{"common"},
		"create_labels": true, "estimate": 3, "sprint": "Shared", "fix_version": "v1", "parent": epic}))
	b := key(call("create_task", map[string]any{"project": "infra", "title": "infra b", "assignee": "bob", "estimate": 2, "sprint": "Shared"}))
	watch(a)
	call("add_comment", map[string]any{"id": a, "text": "infra comment"})
	call("log_work", map[string]any{"id": a, "hours": 1.5})
	call("update_task", map[string]any{"id": b, "status": "in_progress"})
	call("save_filter", map[string]any{"name": "mixed", "jql": "status in (in_progress, todo)"})
	bot, botID := agentWithRole(t, srv, owner, "claude-reader", "developer")
	setRole(t, owner, "aside", botID, "")
	carol, err := st.CreateUser(ctx, store.UserInput{Username: "carol", Password: "carol-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	if hidden {
		var wf struct{ ID int64 }
		_ = json.Unmarshal([]byte(call("create_workflow", map[string]any{"name": "zq-flow", "statuses": []map[string]any{
			{"key": "zqtodo", "label": "zq-todo", "category": "backlog"}, {"key": "zqstate", "label": "zq-state", "category": "active"},
			{"key": "zqdone", "label": "zq-done", "category": "done"}}})), &wf)
		call("create_project", map[string]any{"key": "zqhid", "prefix": "ZQH", "name": "zq-project", "workflow_id": wf.ID})
		// настройки доски — не по умолчанию: иначе чужая настройка от отсутствующей не отличалась бы
		call("set_board_settings", map[string]any{"project": "zqhid", "show_backlog": false, "collapse_groups": true})
		setRole(t, owner, "zqhid", botID, "")
		if err := st.SetMember(ctx, "zqhid", carol.ID, store.RoleEditor); err != nil {
			t.Fatal(err)
		}
		call("create_version", map[string]any{"project": "zqhid", "name": "zqver"})
		hEpic := key(call("create_task", map[string]any{"project": "zqhid", "title": "zq-epic", "type": "epic", "estimate": 8}))
		h := key(call("create_task", map[string]any{"project": "zqhid", "title": "zq-ghost-title", "description": "zq-ghost-desc",
			"assignee": "bob", "tags": []string{"zqlabel", "common"}, "create_labels": true, "estimate": 13, "sprint": "Shared",
			"fix_version": "zqver", "parent": hEpic, "due": "2027-01-01"}))
		call("create_task", map[string]any{"project": "zqhid", "title": "zq-ghost-own", "assignee": "zqghost", "estimate": 8})
		call("create_task", map[string]any{"project": "zqhid", "title": "zq-child", "assignee": "bob", "estimate": 5, "parent": epic})
		call("update_task", map[string]any{"id": h, "status": "zqstate"})
		call("link_tasks", map[string]any{"from": b, "to": h, "type": "blocked_by"})
		// участница была в zqhid, подписалась на задачу и потеряла доступ: прежние подписки не должны ничего нести
		if err := st.SetMember(ctx, "zqhid", u.ID, store.RoleEditor); err != nil {
			t.Fatal(err)
		}
		watch(h)
		if err := st.SetMember(ctx, "zqhid", u.ID, ""); err != nil {
			t.Fatal(err)
		}
		call("add_comment", map[string]any{"id": h, "text": "zq-ghost-comment @alice"})
		call("log_work", map[string]any{"id": h, "hours": 2.5, "comment": "zq-work"})
		call("attach_file", map[string]any{"task": h, "name": "zq-ghost.txt", "text": "zq"})
		call("save_filter", map[string]any{"name": "zq-filter", "jql": "project = zqhid"})
		call("save_filter", map[string]any{"name": "zq-status", "jql": "status = zqstate OR type = bug"})
		call("save_filter", map[string]any{"name": "mixed", "jql": "status in (zqtodo, in_progress, zqstate, todo, zqdone)"})
	}
	return zqWorld{admin: owner, member: alice, carol: mustLogin(t, srv, "carol", "carol-password-1"), srv: srv, bot: bot,
		readers: map[string]zqGet{"участник": zqBySession(t, alice),
			"агент": func(path string) (int, []byte) { return withToken(t, srv, bot, "GET", path, nil) }}}
}

var zqTimeRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}([T ][0-9:.]+(Z|[+-]\d{2}:?\d{2})?)?`)

// zqNorm — без времён и порядка (сортировка по updated сдвигается, когда к задаче infra цепляется чужое);
// пустая ссылка на скрытую задачу ({"hidden":true}) видна по замыслу (README, «Невидимое не существует»).
func zqNorm(s string) string {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return zqTimeRe.ReplaceAllString(s, "T")
	}
	b, _ := json.Marshal(zqWalk(v))
	return string(b)
}

// zqDropBlocked убирает счётчик «blocked» из board_counts и mine_counts дашборда.
func zqDropBlocked(t *testing.T, b []byte) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("дашборд не JSON: %s", b)
	}
	for _, k := range []string{"board_counts", "mine_counts"} {
		cs, ok := m[k].([]any)
		if !ok {
			t.Fatalf("дашборд без %s: %s", k, b)
		}
		out := cs[:0]
		for _, c := range cs {
			if c.(map[string]any)["key"] != "blocked" {
				out = append(out, c)
			}
		}
		m[k] = out
	}
	b, _ = json.Marshal(m)
	return b
}

func zqWalk(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range x {
			if k == "partial" || strings.HasSuffix(k, "_at") || strings.HasPrefix(k, "age") || k == "updated" || k == "created" || k == "etag" {
				continue
			}
			out[k] = zqWalk(val)
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		keys := map[int]string{}
		for _, e := range x {
			if m, ok := e.(map[string]any); ok && m["hidden"] == true {
				continue
			}
			n := zqWalk(e)
			b, _ := json.Marshal(n)
			keys[len(out)] = string(b)
			out = append(out, n)
		}
		idx := make([]int, len(out))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(i, j int) bool { return keys[idx[i]] < keys[idx[j]] })
		sorted := make([]any, len(out))
		for i, j := range idx {
			sorted[i] = out[j]
		}
		return sorted
	case string:
		return zqTimeRe.ReplaceAllString(x, "T")
	}
	return v
}

type zqReq struct {
	path string
	// echo — в адресе ссылка на чужое: метку может вернуть эхо, сверяется только равенство миров
	echo bool
	// design — различие миров задумано: проверяется только метка
	design bool
	// noBlocked — сверка без счётчиков «blocked» (board_counts/mine_counts): видимая задача, заблокированная
	// невидимой, заблокирована и для участника — по замыслу, как ?blocked=true; остальные счётчики равны
	noBlocked bool
	// bait — администратор здесь чужое видит, иначе проверка участника ничего не доказывает
	bait bool
}

func zqRequests() []zqReq {
	c := func(p string) zqReq { return zqReq{path: p} }
	e := func(p string) zqReq { return zqReq{path: p, echo: true} }
	b := func(p string) zqReq { return zqReq{path: p, bait: true} }
	q := func(p, k, v string) string {
		return p + "?" + k + "=" + strings.NewReplacer(" ", "+", "=", "%3D", "(", "%28", ")", "%29").Replace(v)
	}
	out := []zqReq{
		b("/api/v1/issues"),
		c("/api/v1/issues?include_done=true&include_archived=true&archived_projects=true"),
		c("/api/v1/issues?assignee=bob"),
		c("/api/v1/issues?tag=common"),
		c("/api/v1/issues?sprint=Shared"),
		c("/api/v1/issues?backlog=true"),
		c("/api/v1/issues?parent=INF-1"),
		{path: "/api/v1/issues?blocked=true", design: true},
		e("/api/v1/issues?q=zq"),
		e("/api/v1/issues?project=zqhid"),
		e("/api/v1/issues?tag=zqlabel"),
		e("/api/v1/issues?assignee=zqghost"),
		e("/api/v1/issues?parent=ZQH-1"),
		e("/api/v1/issues?status=zqstate"),
		e("/api/v1/issues?status=in_progress,zqstate"),
		e("/api/v1/issues/ZQH-2"),
		e("/api/v1/issues/ZQH-2/comments"),
		e("/api/v1/issues/ZQH-2/events"),
		e("/api/v1/issues/ZQH-2/watchers"),
		e("/api/v1/issues/ZQH-2/worklog"),
		e("/api/v1/issues/ZQH-2/attachments"),
		c("/api/v1/summary"),
		c("/api/v1/summary?archived_projects=true"),
		b("/api/v1/meta"),
		c("/api/v1/fields"),
		b("/api/v1/labels"),
		b("/api/v1/projects"),
		c("/api/v1/projects/infra/board"),
		c("/api/v1/projects/infra/versions"),
		c("/api/v1/projects/infra/workflow"),
		c("/api/v1/projects/infra/checklists"),
		e("/api/v1/projects/zqhid/board"),
		e("/api/v1/projects/zqhid/versions"),
		e("/api/v1/projects/zqhid/workflow"),
		e("/api/v1/projects/zqhid/checklists"),
		b("/api/v1/activity"),
		e("/api/v1/activity?project=zqhid"),
		b("/api/v1/notifications?who=alice"),
		c("/api/v1/notifications?who=alice&unread=true"),
		{path: "/api/v1/dashboard", noBlocked: true},
		{path: "/api/v1/dashboard?assignee=bob", noBlocked: true},
		b("/api/v1/status"),
		c("/api/v1/status?label=common"),
		e("/api/v1/status?project=zqhid"),
		b("/api/v1/statuses"),
		b("/api/v1/workflows"),
		c("/api/v1/sprints"),
		c("/api/v1/sprints?closed=true"),
		c("/api/v1/roadmap?project=infra"),
		e("/api/v1/roadmap?project=zqhid"),
		c("/api/v1/reports/burndown?sprint=Shared"),
		c("/api/v1/reports/velocity"),
		c("/api/v1/reports/flow?unit=points"),
		c("/api/v1/reports/flow?project=infra"),
		e("/api/v1/reports/flow?project=zqhid"),
		c("/api/v1/reports/releases?project=infra"),
		e("/api/v1/reports/releases?project=zqhid"),
		b("/api/v1/filters"),
		c("/api/v1/filters?counts=1"),
		e("/api/v1/filters/zq-status"),
		b("/api/v1/search?filter=mixed"),
		b(q("/api/v1/search", "jql", "priority = P2")),
		c(q("/api/v1/search", "jql", "assignee = bob")),
		c(q("/api/v1/search", "jql", "label = common")),
		c(q("/api/v1/search", "jql", "sprint = Shared")),
		c(q("/api/v1/search", "jql", "text ~ ghost")),
		c(q("/api/v1/search", "jql", "project = nope")),
		c(q("/api/v1/search", "jql", "parent = 5")),
		c(q("/api/v1/search", "jql", "fixVersion = 2")),
		c(q("/api/v1/search", "jql", "issue in linkedIssues(INF-3)")),
		e(q("/api/v1/search", "jql", "project = zqhid")),
		e(q("/api/v1/search", "jql", "project = ZQH")),
		e(q("/api/v1/search", "jql", "label = zqlabel")),
		e(q("/api/v1/search", "jql", "assignee = zqghost")),
		e(q("/api/v1/search", "jql", "parent = ZQH-1")),
		e(q("/api/v1/search", "jql", "status = zqstate")),
		c(q("/api/v1/jql/suggest", "q", "")),
		c(q("/api/v1/jql/suggest", "q", "project = ")),
		b(q("/api/v1/jql/suggest", "q", "label = ")),
		b(q("/api/v1/jql/suggest", "q", "assignee = ")),
		b(q("/api/v1/jql/suggest", "q", "status = ")),
		c(q("/api/v1/jql/suggest", "q", "fixVersion = ")),
		c(q("/api/v1/jql/suggest", "q", "sprint = ")),
		c(q("/api/v1/jql/suggest", "q", "parent = ")),
		c(q("/api/v1/jql/suggest", "q", "key = ")),
		e(q("/api/v1/jql/suggest", "q", "label = zq")),
		e(q("/api/v1/jql/suggest", "q", "project = zqhid AND status = ")),
		c(q("/api/v1/command/suggest", "q", "")),
		b(q("/api/v1/command/suggest", "q", "tag ")),
		b(q("/api/v1/command/suggest", "q", "assignee ")),
		c(q("/api/v1/command/suggest", "q", "state ")),
		c(q("/api/v1/command/suggest", "q", "version ")),
		b(q("/api/v1/command/suggest", "q", "parent ")),
		e(q("/api/v1/command/suggest", "q", "tag zq")),
	}
	// перебор номеров: невидимое обязано отвечать так же, как несуществующее
	for i := 1; i <= 9; i++ {
		out = append(out, c(fmt.Sprintf("/api/v1/issues/%d", i)), c(fmt.Sprintf("/api/v1/issues/%d/comments", i)),
			c(fmt.Sprintf("/api/v1/issues/%d/events", i)), c(fmt.Sprintf("/api/v1/issues/%d/watchers", i)),
			c(fmt.Sprintf("/api/v1/issues/%d/worklog", i)), c(fmt.Sprintf("/api/v1/issues/%d/attachments", i)))
	}
	for i := 1; i <= 3; i++ {
		out = append(out, c(fmt.Sprintf("/api/v1/versions/%d", i)), c(fmt.Sprintf("/api/v1/workflows/%d", i)),
			c(fmt.Sprintf("/api/v1/sprints/%d", i)), c(fmt.Sprintf("/api/v1/filters/%d", i)), c(fmt.Sprintf("/api/v1/attachments/%d", i)),
			c(fmt.Sprintf("/api/v1/attachments/%d/raw", i)))
	}
	for i := 1; i <= 30; i++ {
		out = append(out, c(fmt.Sprintf("/api/v1/comments/%d/history", i)))
	}
	return out
}

// Страницы: метка чужого и равенство миров (без времён и токенов формы). Списки — с явным порядком: сортировка
// по updated сдвигается, когда к задаче infra цепляется чужое.
var zqPages = []string{"/", "/backlog", "/status", "/activity", "/inbox", "/roadmap?project=infra", "/reports",
	"/releases", "/sprints", "/sprints/plan", "/browse/INF-2", "/search?jql=priority+%3D+P2+ORDER+BY+key",
	"/search?jql=label+%3D+common+ORDER+BY+key"}

// zqPagesForeign — страницы с ключом чужого проекта в адресе: ключ возвращает эхо, поэтому сверяются код и равенство
// с миром, где такого проекта нет.
var zqPagesForeign = func() []string {
	out := []string{"/settings/projects/zqhid", "/search?jql=priority+%3D+P2+ORDER+BY+key&project=zqhid", "/?project=zqhid&sprint=",
		"/?project=zqhid&archived_projects=1", "/browse/INF-2?project=zqhid", "/backlog?project=zqhid&group=status"}
	for _, p := range []string{"/", "/backlog", "/search", "/inbox", "/sprints", "/sprints/plan", "/reports", "/releases", "/roadmap",
		"/activity", "/status", "/account"} {
		out = append(out, p+"?project=zqhid")
	}
	return out
}()

// zqPagesDesign — страницы с пустой ссылкой на скрытую задачу (связь, подзадача) или счётчиком «Blocked» от неё:
// различие миров по замыслу, сверяется только метка.
var zqPagesDesign = []string{"/dashboard", "/browse/INF-1", "/browse/INF-3"}

// Маршруты чтения, закрытые участнику целиком (только администратору) или без данных проектов (свои токены).
var zqAdminOnly = map[string]bool{"/audit": true, "/users": true, "/projects/{key}/members": true,
	"/admin/legacy-usage": true, "/users/{id}/tokens": true,
	"/roles": true, "/groups": true, "/permission-schemes": true, "/projects/{key}/access": true}

func TestRESTMemberSeesNothingOfForeignProject(t *testing.T) {
	hid, clean := zqSeed(t, true), zqSeed(t, false)
	covered := map[string]bool{}
	for who, member := range hid.readers {
		zqCrawl(t, who, hid, member, clean.readers[who], covered)
	}
	for _, r := range zqAPIRoutes(t) {
		if !covered[r] && !zqAdminOnly[r] {
			t.Errorf("маршрут чтения GET %s не проверен на невидимость чужого проекта", r)
		}
	}
}

// Второй участник того же мира: carol видит только zqhid, и ничего из infra — ни в REST, ни на страницах.
func TestSecondMemberSeesNothingOfFirstProject(t *testing.T) {
	hid := zqSeed(t, true)
	infra := regexp.MustCompile(`INF-\d|infra (epic|a|b|comment)`)
	paths := append([]string{"/browse/ZQH-2", "/browse/ZQH-4"}, append(zqPages, zqPagesDesign...)...)
	for _, r := range zqRequests() {
		paths = append(paths, r.path)
	}
	for _, p := range paths {
		if strings.Contains(p, "INF") || strings.Contains(p, "infra") {
			continue
		}
		code, b := hid.carol.do(t, "GET", p, nil)
		if m := infra.Find(b); m != nil || code >= 500 {
			t.Errorf("%s (%d): видно чужое %q:\n%s", p, code, m, zqCut(b))
		}
	}
	// родитель из infra: ни номера, ни «есть родитель» в поиске
	_, b := hid.carol.do(t, "GET", "/api/v1/issues/ZQH-4", nil)
	if !strings.Contains(string(b), "zq-child") || regexp.MustCompile(`"parent":\s*[1-9]`).Match(b) {
		t.Errorf("задача с невидимым родителем: %s", zqCut(b))
	}
	_, b = hid.carol.do(t, "GET", "/api/v1/search?jql=project+%3D+zqhid+AND+parent+is+EMPTY", nil)
	if !strings.Contains(string(b), "zq-child") {
		t.Errorf("parent is EMPTY не вернул задачу с невидимым родителем: %s", zqCut(b))
	}
	// отказ записи не называет скрытого родителя
	var own struct{ ID int64 }
	_, b = hid.carol.do(t, "GET", "/api/v1/issues/ZQH-1", nil)
	if json.Unmarshal(b, &own) != nil || own.ID == 0 {
		t.Fatalf("ZQH-1: %s", zqCut(b))
	}
	code, b := hid.carol.do(t, "POST", "/api/v1/issues/ZQH-4/links", map[string]any{"type": "subtask_of", "to": own.ID})
	if code != 400 || !strings.Contains(string(b), "the hidden issue") || infra.Match(b) {
		t.Errorf("второй родитель при скрытом первом: %d %s", code, zqCut(b))
	}
}

// Спринт, часть которого скрыта: числа по видимому и пометка; тому, кто видит всё, — без пометки.
func TestSharedSprintIsMarkedPartial(t *testing.T) {
	hid, clean := zqSeed(t, true), zqSeed(t, false)
	sprint := func(b []byte) (sp struct {
		Points  int
		Partial bool
	}) {
		var page struct{ Items []json.RawMessage }
		if err := json.Unmarshal(b, &page); err != nil || len(page.Items) != 1 {
			t.Fatalf("спринты: %v %s", err, b)
		}
		_ = json.Unmarshal(page.Items[0], &sp)
		return sp
	}
	for who, get := range hid.readers {
		_, b := get("/api/v1/sprints")
		if sp := sprint(b); sp.Points != 5 || !sp.Partial {
			t.Errorf("%s: %+v", who, sp)
		}
		if _, b := get("/sprints"); !bytes.Contains(b, []byte("partial")) {
			t.Errorf("%s: на странице спринтов нет пометки", who)
		}
		_, b = clean.readers[who]("/api/v1/sprints")
		if sp := sprint(b); sp.Partial {
			t.Errorf("%s: пометка без скрытых задач: %+v", who, sp)
		}
	}
	if sp := sprint(hid.admin.want(t, "GET", "/api/v1/sprints", nil, 200)); sp.Points != 18 || sp.Partial {
		t.Errorf("администратор: %+v", sp)
	}
}

// Инструменты чтения MCP по личному токену агента фильтруются так же, как REST.
func TestAgentTokenReadsMCPFiltered(t *testing.T) {
	hid := zqSeed(t, true)
	for name, args := range map[string]map[string]any{
		"list_projects": {}, "list_tasks": {"include_done": true}, "search_tasks": {"jql": "priority = P2"}, "list_sprints": {},
		"get_summary": {}, "get_meta": {}, "list_labels": {}, "project_activity": {}, "list_workflows": {}, "get_dashboard": {}, "get_status": {},
	} {
		ok, text := mcpTool(t, hid.srv, hid.bot, name, args)
		if !ok || strings.Contains(strings.ToLower(text), zqMark) {
			t.Errorf("%s: %v %s", name, ok, zqCut([]byte(text)))
		}
	}
	if ok, text := mcpTool(t, hid.srv, hid.bot, "get_task", map[string]any{"id": "ZQH-2"}); ok || strings.Contains(text, "ghost") {
		t.Errorf("get_task чужой: %v %s", ok, text)
	}
}

func zqCrawl(t *testing.T, who string, hid zqWorld, member, clean zqGet, covered map[string]bool) {
	t.Helper()
	for _, r := range zqRequests() {
		covered[zqRoute(r.path)] = true
		if r.bait {
			if _, b := hid.admin.do(t, "GET", r.path, nil); !strings.Contains(strings.ToLower(string(b)), zqMark) {
				t.Errorf("%s: администратор не видит чужого — приманка не сработала:\n%s", r.path, zqCut(b))
			}
		}
		code, got := member(r.path)
		if code >= 500 {
			t.Errorf("%s: %d %s", r.path, code, zqCut(got))
			continue
		}
		if !r.echo && strings.Contains(strings.ToLower(string(got)), zqMark) {
			t.Errorf("%s, %s: видно чужое:\n%s", who, r.path, zqCut(got))
			continue
		}
		if r.design {
			continue
		}
		wcode, want := clean(r.path)
		if r.noBlocked {
			got, want = zqDropBlocked(t, got), zqDropBlocked(t, want)
		}
		if code != wcode || zqNorm(string(got)) != zqNorm(string(want)) {
			t.Errorf("%s, %s: ответ зависит от чужого проекта:\nс ним (%d):  %s\nбез него (%d): %s", who, r.path, code, zqCut(got), wcode, zqCut(want))
		}
	}
	for _, p := range zqPagesForeign {
		code, b := member(p)
		wcode, w := clean(p)
		if g, c := zqPage(b), zqPage(w); code != wcode || g != c {
			t.Errorf("%s, страница %s: %d, без чужого проекта %d: %s", who, p, code, wcode, zqFirstDiff(g, c))
		}
	}
	design := map[string]bool{}
	for _, p := range zqPagesDesign {
		design[p] = true
	}
	for _, p := range append(zqPages, zqPagesDesign...) {
		code, b := member(p)
		if code != 200 {
			t.Errorf("%s, страница %s: %d", who, p, code)
			continue
		}
		if strings.Contains(strings.ToLower(string(b)), zqMark) {
			i := strings.Index(strings.ToLower(string(b)), zqMark)
			t.Errorf("%s, страница %s: видно чужое: …%s…", who, p, b[max(0, i-200):min(len(b), i+100)])
			continue
		}
		if design[p] {
			continue
		}
		_, w := clean(p)
		if g, c := zqPage(b), zqPage(w); g != c {
			t.Errorf("%s, страница %s зависит от чужого проекта: %s", who, p, zqFirstDiff(g, c))
		}
	}
}

// zqPage — страница без меняющегося от прогона к прогону: времён, токенов формы, номеров ревизий.
var zqVolatileRe = regexp.MustCompile(`(?i)(csrf[^"]*"\s*(content|value)="[^"]*"|\d{4}-\d{2}-\d{2}[T ][0-9:.]+Z?|\b\d+\s*(s|m|h|d|min|sec)\b ago)`)

// zqPartialRe — пометка «частично» у спринта: различие миров по замыслу.
var zqPartialRe = regexp.MustCompile(` ?<span class="chip" title="[^"]*">partial</span>`)

func zqPage(b []byte) string {
	return zqVolatileRe.ReplaceAllString(zqTimeRe.ReplaceAllString(zqPartialRe.ReplaceAllString(string(b), ""), "T"), "V")
}

func zqFirstDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return fmt.Sprintf("с ним …%s… / без него …%s…", a[max(0, i-150):min(len(a), i+150)], b[max(0, i-150):min(len(b), i+150)])
}

func zqCut(b []byte) string {
	if len(b) > 1500 {
		return string(b[:1500]) + "…"
	}
	return string(b)
}

var zqSegRe = regexp.MustCompile(`^(\d+|INF-\d+|ZQH-\d+)$`)

// zqRoute — шаблон маршрута по адресу запроса: /api/v1/issues/INF-3/events -> /issues/{id}/events.
func zqRoute(path string) string {
	path, _, _ = strings.Cut(strings.TrimPrefix(path, "/api/v1"), "?")
	seg := strings.Split(path, "/")
	for i, s := range seg {
		switch {
		case zqSegRe.MatchString(s):
			seg[i] = "{id}"
		case i == 2 && seg[1] == "projects":
			seg[i] = "{key}"
		}
	}
	return strings.Join(seg, "/")
}

var zqAPIRe = regexp.MustCompile(`mux\.api\("GET (/[^"]*)"`)

// zqAPIRoutes — все маршруты чтения REST из исходников пакета: новый обязан попасть в таблицу.
func zqAPIRoutes(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range zqAPIRe.FindAllSubmatch(b, -1) {
			seen[string(m[1])] = true
		}
	}
	if len(seen) < 20 {
		t.Fatalf("маршрутов чтения подозрительно мало: %v", seen)
	}
	out := make([]string, 0, len(seen))
	for r := range seen {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

var zqIDRe = regexp.MustCompile(`"(id|rank|comment_id)":\s*("[^"]*"|\d+)`)

// zqWrite — ответ записи для сверки миров: номера новых строк сдвинуты на число чужих.
func zqWrite(b []byte) string { return zqNorm(zqIDRe.ReplaceAllString(string(b), `"$1":0`)) }

type zqDo func(t *testing.T, method, path string, body any) (int, []byte)

// Метка, стоящая только на невидимых задачах, для записи — несуществующая: ответы и след обоих миров равны.
func TestRESTWriteDoesNotRevealForeignLabel(t *testing.T) {
	type req struct {
		method, path string
		body         map[string]any
	}
	r := func(method, path string, kv ...any) req {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return req{method, "/api/v1" + path, m}
	}
	tags := func(s ...string) []string { return s }
	refused := []req{
		r("POST", "/issues", "project", "infra", "title", "x", "tags", tags("zqlabel")),
		r("POST", "/issues", "project", "infra", "title", "x", "tags", tags("common", " #ZQlabel ", "zqnone")),
		r("PATCH", "/issues/INF-3", "tags", tags("zqlabel")),
		r("PATCH", "/issues/INF-2", "tags", tags("common", "ZQLABEL")),
		r("POST", "/issues/bulk", "ids", tags("INF-2", "INF-3"), "add_labels", tags("zqlabel")),
		r("POST", "/issues/bulk", "ids", tags("INF-3"), "add_labels", tags("zqlabel"), "dry_run", true),
		r("POST", "/command", "ids", tags("INF-3"), "command", "tag zqlabel"),
		r("POST", "/command", "ids", tags("INF-3"), "command", "tag zqlabel", "dry_run", true),
	}
	accepted := []req{
		r("PATCH", "/issues/INF-3", "tags", tags("common"), "create_labels", true),
		r("POST", "/issues", "project", "infra", "title", "x", "tags", tags("common")),
		r("POST", "/issues/bulk", "ids", tags("INF-3"), "remove_labels", tags("zqlabel")),
	}
	for who, by := range map[string]func(w zqWorld) zqDo{
		"участник": func(w zqWorld) zqDo { return w.member.do },
		"агент": func(w zqWorld) zqDo {
			return func(t *testing.T, method, path string, body any) (int, []byte) {
				return withToken(t, w.srv, w.bot, method, path, body)
			}
		},
	} {
		t.Run(who, func(t *testing.T) {
			hid, clean := zqSeed(t, true), zqSeed(t, false)
			a, b := by(hid), by(clean)
			same := func(q req, code int) {
				t.Helper()
				gc, got := a(t, q.method, q.path, q.body)
				wc, want := b(t, q.method, q.path, q.body)
				if gc != wc || zqWrite(got) != zqWrite(want) {
					t.Errorf("%s %s %v: ответ выдаёт чужую метку:\n%d %s\n%d %s", q.method, q.path, q.body, gc, zqCut(got), wc, zqCut(want))
				}
				if wc != code {
					t.Errorf("%s %s %v: %d, ждали %d: %s", q.method, q.path, q.body, wc, code, zqCut(want))
				}
			}
			state := func() {
				t.Helper()
				for _, p := range []string{"/issues", "/issues/INF-2", "/issues/INF-3", "/issues/INF-3/events", "/issues/INF-5", "/labels", "/meta"} {
					gc, got := a(t, "GET", "/api/v1"+p, nil)
					wc, want := b(t, "GET", "/api/v1"+p, nil)
					if gc != wc || zqWrite(got) != zqWrite(want) {
						t.Errorf("GET %s после записи: миры различаются: %s", p, zqFirstDiff(zqWrite(got), zqWrite(want)))
					}
				}
			}
			// три шага: поставить с созданием, снять, поставить без него
			same(r("PATCH", "/issues/INF-3", "tags", tags("zqlabel"), "create_labels", true), 400)
			same(r("PATCH", "/issues/INF-3", "tags", []string{}), 200)
			state()
			same(r("PATCH", "/issues/INF-3", "tags", tags("zqlabel")), 400)
			for _, q := range refused {
				same(q, 400)
				q.body["create_labels"] = true
				same(q, 400)
			}
			if code, _ := a(t, "GET", "/api/v1/issues/INF-5", nil); code != 404 {
				t.Errorf("отказ оставил задачу: %d", code)
			}
			state()
			for _, q := range accepted {
				same(q, map[bool]int{true: 201, false: 200}[q.method == "POST" && q.path == "/api/v1/issues"])
			}
			state()

			hid.admin.want(t, "PATCH", "/api/v1/issues/INF-1", map[string]any{"tags": tags("zqlabel")}, 200)
		})
	}
}

// Запись по ключу чужого проекта отвечает как по несуществующему.
func TestRESTWriteDoesNotRevealForeignProject(t *testing.T) {
	hid, clean := zqSeed(t, true), zqSeed(t, false)
	type m = map[string]any
	reqs := []struct {
		method, path string
		body         any
	}{
		{"PATCH", "/projects/zqhid", m{"name": "x"}},
		{"DELETE", "/projects/zqhid", nil},
		{"POST", "/projects/zqhid/archive", m{"confirm": true}},
		{"POST", "/projects/zqhid/unarchive", m{}},
		{"POST", "/projects/zqhid/workflow", m{"workflow_id": 1, "dry_run": true}},
		{"PUT", "/projects/zqhid/checklists", m{"cf_dor": m{"enabled": true, "mode": "warn"}}},
		{"PUT", "/projects/zqhid/board", m{"show_backlog": true}},
		{"POST", "/projects/zqhid/versions", m{"name": "x"}},
		{"PUT", "/projects/zqhid/members", m{"user_id": 1, "role": "viewer"}},
		{"GET", "/projects/zqhid/members", nil},
		{"GET", "/projects/zqhid/access", nil},
		{"PUT", "/projects/zqhid/access/scheme", m{"scheme": 1}},
		{"PUT", "/projects/zqhid/access/members", m{"user_id": 1, "role": "viewer"}},
		{"POST", "/issues", m{"title": "x", "project": "zqhid"}},
		{"PATCH", "/issues/INF-2", m{"project": "zqhid"}},
		{"POST", "/issues/bulk", m{"ids": []string{"INF-2"}, "project": "zqhid", "dry_run": true}},
		{"POST", "/command", m{"ids": []string{"INF-2"}, "command": "project zqhid", "dry_run": true}},
	}
	for who, by := range map[string]func(w zqWorld) zqDo{
		"участник": func(w zqWorld) zqDo { return w.member.do },
		"агент": func(w zqWorld) zqDo {
			return func(t *testing.T, method, path string, body any) (int, []byte) {
				return withToken(t, w.srv, w.bot, method, path, body)
			}
		},
	} {
		for _, r := range reqs {
			gc, got := by(hid)(t, r.method, "/api/v1"+r.path, r.body)
			wc, want := by(clean)(t, r.method, "/api/v1"+r.path, r.body)
			if gc != wc || zqWrite(got) != zqWrite(want) || wc < 400 {
				t.Errorf("%s, %s %s:\nс чужим:  %d %s\nбез него: %d %s", who, r.method, r.path, gc, zqCut(got), wc, zqCut(want))
			}
		}
	}
}

// Чужой статус и скрытый фильтр для записи фильтра — несуществующие: ответы обоих миров равны.
func TestRESTWriteDoesNotRevealForeignFilter(t *testing.T) {
	hid, clean := zqSeed(t, true), zqSeed(t, false)
	zqLabelTwin(t, hid)
	num := zqStatusID(t, hid, "zqstate")
	todo := zqStatusID(t, clean, "todo")
	if n := zqStatusID(t, hid, "todo"); n != todo {
		t.Fatalf("номера todo: %d и %d", n, todo)
	}
	jql := func(q string) map[string]any { return map[string]any{"name": "own", "jql": q} }
	for _, r := range []struct {
		method, path string
		body         any
		code         int
	}{
		{"PATCH", "/2", map[string]any{"name": "x"}, 404},
		{"PATCH", "/3", map[string]any{"jql": "type = bug"}, 404},
		{"PATCH", "/999", map[string]any{"name": "x"}, 404},
		{"DELETE", "/2", nil, 404},
		{"DELETE", "/3", nil, 404},
		{"PATCH", "/1", map[string]any{"name": "x"}, 403},
		{"POST", "", jql("status = zqstate"), 400},
		{"POST", "", jql(`status = "zq-state"`), 400},
		{"POST", "", jql(fmt.Sprintf("status = #%d", num)), 400},
		{"POST", "", jql(fmt.Sprintf("status = #%d/%d", todo, num)), 201},
		{"GET", "/own", nil, 200},
		{"PATCH", "/own-id", map[string]any{"jql": `status = "In Progress"`}, 200},
		{"GET", "/own", nil, 200},
		{"DELETE", "/own-id", nil, 200},
	} {
		ask := func(w zqWorld) (int, string) {
			p := r.path
			if p == "/own-id" {
				var f struct{ ID int64 }
				_ = json.Unmarshal(w.member.want(t, "GET", "/api/v1/filters/own", nil, 200), &f)
				p = fmt.Sprintf("/%d", f.ID)
			}
			code, b := w.member.do(t, r.method, "/api/v1/filters"+p, r.body)
			if r.method == "DELETE" && code == 200 {
				return code, "" // в ответе номер своего фильтра, он в мирах разный
			}
			return code, zqWrite(b)
		}
		gc, got := ask(hid)
		wc, want := ask(clean)
		if gc != wc || got != want || wc != r.code {
			t.Errorf("%s %s %v, ждали %d:\n%d %s\n%d %s", r.method, r.path, r.body, r.code, gc, got, wc, want)
		}
	}
	// смешанный фильтр удаляет участник: журнал настроек называет все ключи
	hid.member.want(t, "POST", "/api/v1/filters", map[string]any{"name": "own", "jql": "status = in_progress"}, 201)
	var own struct{ ID int64 }
	_ = json.Unmarshal(hid.member.want(t, "GET", "/api/v1/filters/own", nil, 200), &own)
	p := fmt.Sprintf("/api/v1/filters/%d", own.ID)
	hid.admin.want(t, "PATCH", p, map[string]any{"jql": "status in (in_progress, zqdone)"}, 200)
	hid.member.want(t, "DELETE", p, nil, 200)
	var log struct {
		Items []struct{ Subject, Text string }
	}
	raw := hid.admin.want(t, "GET", "/api/v1/audit", nil, 200)
	_ = json.Unmarshal(raw, &log)
	if len(log.Items) == 0 || !strings.Contains(log.Items[0].Text, "in_progress, zqdone") {
		t.Errorf("журнал об удалении: %s", zqCut(raw))
	}
	// хранимое не тронуто: администратор видит оба фильтра целиком
	b := string(hid.admin.want(t, "GET", "/api/v1/filters", nil, 200))
	for _, q := range []string{"status in (zqtodo, in_progress, zqstate, todo, zqdone)", "status = zqstate OR type = bug"} {
		if !strings.Contains(b, q) {
			t.Errorf("администратору нет %q: %s", q, b)
		}
	}
}

// Метки создаёт тот, кто видит все проекты, архивные тоже; остальным интерфейс создание не предлагает.
func TestNewLabelNeedsViewOfEveryProject(t *testing.T) {
	srv, st := usersServer(t, "infra", "aside")
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	u, err := st.CreateUser(context.Background(), store.UserInput{Username: "dave", Password: "dave-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	bot, botID := agentWithRole(t, srv, owner, "claude-wide", "developer")
	setRole(t, owner, "infra", u.ID, "developer")
	owner.want(t, "POST", "/api/v1/issues", map[string]any{"project": "infra", "title": "x"}, 201)
	owner.want(t, "POST", "/api/v1/projects/aside/archive", map[string]any{"confirm": true}, 200)
	dave := mustLogin(t, srv, "dave", "dave-password-1")
	for _, wide := range []bool{true, false} {
		role := map[bool]string{true: "developer", false: ""}[wide]
		setRole(t, owner, "aside", u.ID, role)
		setRole(t, owner, "aside", botID, role)
		for who, do := range map[string]zqDo{"участник": dave.do, "агент": func(t *testing.T, method, path string, body any) (int, []byte) {
			return withToken(t, srv, bot, method, path, body)
		}} {
			code, out := do(t, "POST", "/api/v1/issues", map[string]any{"project": "infra", "title": "y", "create_labels": true, "tags": []string{fmt.Sprintf("new-%v-%v", who, wide)}})
			if want := map[bool]int{true: 201, false: 400}[wide]; code != want {
				t.Errorf("%s, видит всё=%v: %d, ждали %d: %s", who, wide, code, want, zqCut(out))
			}
			if !wide && (!strings.Contains(string(out), "someone who sees all projects") || strings.Contains(string(out), "create_labels")) {
				t.Errorf("%s: отказ без подсказки, кто создаёт метки: %s", who, zqCut(out))
			}
			_, out = do(t, "GET", "/api/v1/command/suggest?q=tag+zzz", nil)
			if strings.Contains(string(out), `"create"`) != wide {
				t.Errorf("%s, видит всё=%v: подсказка создания: %s", who, wide, zqCut(out))
			}
		}
		_, page := dave.do(t, "GET", "/browse/INF-1", nil)
		if strings.Contains(string(page), "data-labels-fixed") == wide || strings.Contains(string(page), `data-free="&#43; create label`) != wide {
			t.Errorf("видит всё=%v: страница задачи предлагает создание не по правам", wide)
		}
	}
}
