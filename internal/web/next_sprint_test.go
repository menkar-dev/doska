package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

type nsTask struct {
	ID       int64  `json:"id"`
	Key      string `json:"key"`
	Status   string `json:"status"`
	Category string `json:"category"`
	SprintID *int64 `json:"sprint_id"`
	Next     bool   `json:"next_sprint"`
}

type nsSprint struct {
	Into    string `json:"adopted_into"`
	ID      int64 `json:"id"`
	Tasks   int   `json:"tasks"`
	Points  int   `json:"points"`
	Adopted []struct {
		Key string `json:"key"`
	} `json:"adopted"`
	Skipped []struct {
		Key string `json:"key"`
	} `json:"adopted_skipped"`
}

func nsNew(t *testing.T, srv *httptest.Server, body map[string]any) nsTask {
	t.Helper()
	var x nsTask
	body["title"], body["author"] = "Invented", "claude-test"
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", body, 201), &x)
	return x
}

func nsGet(t *testing.T, srv *httptest.Server, id int64) (x nsTask) {
	t.Helper()
	json.Unmarshal(call(t, srv, "GET", fmt.Sprintf("/api/tasks/%d", id), nil, 200), &x)
	return x
}

func nsPatch(t *testing.T, srv *httptest.Server, id int64, body map[string]any, code int) []byte {
	t.Helper()
	body["author"] = "claude-test"
	return call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", id), body, code)
}

func nsFound(t *testing.T, srv *httptest.Server, jql string) map[int64]bool {
	t.Helper()
	var out struct {
		Items []nsTask `json:"items"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/v1/issues?jql="+strings.ReplaceAll(jql, " ", "%20"), nil, 200), &out)
	m := map[int64]bool{}
	for _, x := range out.Items {
		m[x.ID] = true
	}
	return m
}

func TestNextSprintWithoutPlanned(t *testing.T) {
	srv := newTestServer(t)
	marked := nsNew(t, srv, map[string]any{"sprint": "next", "estimate": 3})
	if !marked.Next || marked.SprintID != nil || marked.Category != "backlog" {
		t.Fatalf("создание с next: %+v", marked)
	}
	todo := nsNew(t, srv, map[string]any{})
	nsPatch(t, srv, todo.ID, map[string]any{"status": "ready"}, 200)
	nsPatch(t, srv, todo.ID, map[string]any{"sprint": "next"}, 200)
	if x := nsGet(t, srv, todo.ID); !x.Next || x.Category != "backlog" {
		t.Fatalf("To Do уходит в бэклог: %+v", x)
	}
	// Начатая выходит по тому же правилу, что из спринта (отказ процесса — issue.TestDecideRefusals).
	work := nsNew(t, srv, map[string]any{})
	nsPatch(t, srv, work.ID, map[string]any{"status": "in_progress"}, 200)
	done := nsNew(t, srv, map[string]any{})
	nsPatch(t, srv, done.ID, map[string]any{"status": "cancelled"}, 200)
	nsPatch(t, srv, done.ID, map[string]any{"sprint": "next"}, 400)

	cleared := nsNew(t, srv, map[string]any{"sprint": "next"})
	nsPatch(t, srv, cleared.ID, map[string]any{"sprint": "backlog"}, 200)
	closed := nsNew(t, srv, map[string]any{"sprint": "next"})
	nsPatch(t, srv, closed.ID, map[string]any{"status": "cancelled"}, 200)
	for _, id := range []int64{cleared.ID, closed.ID} {
		if nsGet(t, srv, id).Next {
			t.Fatalf("отметка не снята: %d", id)
		}
	}
	bulk := nsNew(t, srv, map[string]any{})
	call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{bulk.ID}, "sprint": "next", "author": "claude-test"}, 200)
	cmd := nsNew(t, srv, map[string]any{})
	call(t, srv, "POST", "/api/command", map[string]any{"ids": []any{cmd.Key}, "command": "sprint next", "author": "claude-test"}, 200)
	tool := func(name string, args map[string]any) string {
		args["author"] = "claude-test"
		txt, bad := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
		if bad {
			t.Fatalf("%s: %s", name, txt)
		}
		return txt
	}
	viaMCP := nsNew(t, srv, map[string]any{})
	if txt := tool("update_task", map[string]any{"id": viaMCP.Key, "sprint": "next"}); !strings.Contains(txt, `"sprint"`) {
		t.Fatalf("MCP: правка не названа применённой: %s", txt)
	}
	tool("create_task", map[string]any{"project": "infra", "title": "Invented", "sprint": "next"})

	found := nsFound(t, srv, "sprint = next")
	for _, id := range []int64{marked.ID, todo.ID, bulk.ID, cmd.ID, viaMCP.ID} {
		if !found[id] {
			t.Errorf("sprint = next не нашёл %d: %v", id, found)
		}
	}
	if found[cleared.ID] || found[closed.ID] || found[work.ID] || found[done.ID] {
		t.Errorf("лишние: %v", found)
	}
	if other := nsFound(t, srv, "sprint != next"); other[marked.ID] || !other[work.ID] {
		t.Errorf("sprint != next: %v", other)
	}

	// Первый заведённый спринт забирает отмеченные, второй — уже ничего.
	var sp, second nsSprint
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Alpha", "author": "claude-test"}, 201), &sp)
	if len(sp.Adopted) != 6 || sp.Tasks != 6 || sp.Points != 3 || len(sp.Skipped) != 0 {
		t.Fatalf("новый спринт: %+v", sp)
	}
	x := nsGet(t, srv, marked.ID)
	if x.Next || x.SprintID == nil || *x.SprintID != sp.ID || x.Status != "ready" {
		t.Fatalf("переехавшая: %+v", x)
	}
	if h := string(call(t, srv, "GET", fmt.Sprintf("/api/tasks/%d/events?lang=en", marked.ID), nil, 200)); !strings.Contains(h, "next sprint") || !strings.Contains(h, "Alpha") {
		t.Fatalf("история: %s", h)
	}
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Beta", "author": "claude-test"}, 201), &second)
	if len(second.Adopted) != 0 {
		t.Fatalf("второй спринт: %+v", second)
	}
	// Запланированный есть: next — он, без отметки; поиск его находит.
	late := nsNew(t, srv, map[string]any{"sprint": "next"})
	if late.Next || late.SprintID == nil || *late.SprintID != sp.ID {
		t.Fatalf("next при запланированном: %+v", late)
	}
	if found := nsFound(t, srv, "sprint = next"); !found[late.ID] || !found[marked.ID] {
		t.Errorf("ближайший запланированный: %v", found)
	}
}

func TestNextSprintOnCompletion(t *testing.T) {
	srv := newTestServer(t)
	var cur nsSprint
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Alpha", "author": "claude-test"}, 201), &cur)
	queued := nsNew(t, srv, map[string]any{"sprint": "Alpha"})
	work := nsNew(t, srv, map[string]any{"sprint": "Alpha"})
	for _, st := range []string{"ready", "in_progress", "review"} {
		nsPatch(t, srv, work.ID, map[string]any{"status": st}, 200)
	}
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", cur.ID), map[string]any{"author": "claude-test"}, 200)
	out := string(call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/complete", cur.ID), map[string]any{"move_to": "next", "author": "claude-test"}, 200))
	if !strings.Contains(out, `"moved_to_next":true`) {
		t.Fatalf("завершение: %s", out)
	}
	if x := nsGet(t, srv, queued.ID); !x.Next || x.Category != "backlog" {
		t.Fatalf("очередь: %+v", x)
	}
	if x := nsGet(t, srv, work.ID); !x.Next || x.Status != "todo" || x.SprintID != nil {
		t.Fatalf("начатая: %+v", x)
	}
	// Отмеченные не входят ни в отчёт, ни в объём закрытого.
	if v := string(call(t, srv, "GET", "/api/reports/velocity", nil, 200)); strings.Contains(v, "next") {
		t.Fatalf("velocity: %s", v)
	}
	var sp nsSprint
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Beta", "author": "claude-test"}, 201), &sp)
	if len(sp.Adopted) != 2 {
		t.Fatalf("новый спринт: %+v", sp)
	}
	if x := nsGet(t, srv, work.ID); x.Status != "ready" || x.SprintID == nil || *x.SprintID != sp.ID {
		t.Fatalf("бывшая начатая: %+v", x)
	}
}

// Правила входа в спринт действуют и на отмеченных: не пущенная остаётся с отметкой. Архивный проект — только снятие.
func TestNextSprintRulesAndArchive(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/projects", map[string]any{"key": "gate", "name": "Gate", "author": "claude-test"}, 201)
	call(t, srv, "POST", "/api/projects", map[string]any{"key": "old", "name": "Old", "author": "claude-test"}, 201)
	gated := nsNew(t, srv, map[string]any{"project": "gate", "sprint": "next"})
	gone := nsNew(t, srv, map[string]any{"project": "old", "sprint": "next"})
	call(t, srv, "PUT", "/api/projects/gate/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "block"}}, 200)
	patchList(t, srv, gated.ID, "cf_dor", dodAdd, 200)
	call(t, srv, "POST", "/api/projects/old/archive", map[string]any{"confirm": true, "author": "claude-test"}, 200)
	stamp := func() string {
		var x struct {
			At string `json:"updated_at"`
		}
		json.Unmarshal(call(t, srv, "GET", fmt.Sprintf("/api/tasks/%d", gone.ID), nil, 200), &x)
		return x.At
	}
	before := stamp()
	var sp nsSprint
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Alpha", "author": "claude-test"}, 201), &sp)
	if len(sp.Adopted) != 0 || len(sp.Skipped) != 1 || sp.Skipped[0].Key != gated.Key {
		t.Fatalf("новый спринт: %+v", sp)
	}
	if x := nsGet(t, srv, gated.ID); !x.Next || x.SprintID != nil {
		t.Fatalf("не пущенная: %+v", x)
	}
	if x := nsGet(t, srv, gone.ID); x.Next || x.SprintID != nil {
		t.Fatalf("архивная: %+v", x)
	}
	if after := stamp(); after != before {
		t.Errorf("архив тронут: %s → %s", before, after)
	}
}

// Не пущенные правилами не перепрыгивают ближайший запланированный, сколько бы спринтов ни завели.
func TestNextSprintSkippedStayNearest(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/projects", map[string]any{"key": "gate", "name": "Gate", "author": "claude-test"}, 201)
	gated := nsNew(t, srv, map[string]any{"project": "gate", "sprint": "next"})
	gate := func(on bool) {
		call(t, srv, "PUT", "/api/projects/gate/checklists", map[string]any{"cf_dor": map[string]any{"enabled": on, "mode": "block"}}, 200)
	}
	gate(true)
	patchList(t, srv, gated.ID, "cf_dor", dodAdd, 200)
	hint := func(want string) {
		t.Helper()
		for _, p := range []string{"/backlog", "/sprints"} {
			if page := string(call(t, srv, "GET", p+"?lang=en", nil, 200)); !strings.Contains(page, want) {
				t.Errorf("%s: нет подписи %q", p, want)
			}
		}
	}
	hint("The sprint does not exist yet")
	create := func(name string) (sp nsSprint) {
		t.Helper()
		json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": name, "author": "claude-test"}, 201), &sp)
		return sp
	}
	alpha := create("Alpha")
	beta := create("Beta")
	for _, sp := range []nsSprint{alpha, beta} {
		if len(sp.Adopted) != 0 || len(sp.Skipped) != 1 || sp.Into != "Alpha" {
			t.Fatalf("не пущенная: %+v", sp)
		}
	}
	hint("The sprint rules did not let these issues in.")

	// Хвост — в новый спринт, отмеченные — по-прежнему в ближайший.
	open := nsNew(t, srv, map[string]any{"sprint": "Alpha"})
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", alpha.ID), map[string]any{"author": "claude-test"}, 200)
	gate(false)
	var done struct {
		MovedTo string `json:"moved_to"`
		Into    string `json:"adopted_into"`
		Adopted []struct {
			Key string `json:"key"`
		} `json:"adopted"`
	}
	json.Unmarshal(call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/complete", alpha.ID), map[string]any{"move_to": "new", "author": "claude-test"}, 200), &done)
	if done.MovedTo == "" || done.MovedTo == "Beta" || done.Into != "Beta" || len(done.Adopted) != 1 {
		t.Fatalf("завершение: %+v", done)
	}
	if x := nsGet(t, srv, gated.ID); x.Next || x.SprintID == nil || *x.SprintID != beta.ID {
		t.Fatalf("отмеченная: %+v", x)
	}
	if x := nsGet(t, srv, open.ID); x.SprintID == nil || *x.SprintID == beta.ID || *x.SprintID == alpha.ID {
		t.Fatalf("хвост: %+v", x)
	}
}

// Права: наблюдатель «следующий» не ставит; скрытый проект не виден ни в ответе, ни в группе, ни в поиске.
// Спринт общий: заведший его забирает отмеченные и там, где прав у него нет.
func TestNextSprintRights(t *testing.T) {
	srv, _ := usersServer(t, "infra", "secret")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	member := func(name, role string) (*sess, int64) {
		var u struct {
			ID int64 `json:"id"`
		}
		json.Unmarshal(admin.want(t, "POST", "/api/v1/users", map[string]any{"username": name, "password": name + "-password-1", "role": "member"}, 201), &u)
		admin.want(t, "PUT", "/api/v1/projects/infra/access/members", map[string]any{"subject_kind": "user", "subject": fmt.Sprint(u.ID), "role": role}, 200)
		return mustLogin(t, srv, name, name+"-password-1"), u.ID
	}
	lead, _ := member("lena", "administrator")
	viewer, viewerID := member("vera", "viewer")
	add := func(project, title, sprint string) (x nsTask) {
		t.Helper()
		body := map[string]any{"project": project, "title": title}
		if sprint != "" {
			body["sprint"] = sprint
		}
		json.Unmarshal(admin.want(t, "POST", "/api/tasks", body, 201), &x)
		return x
	}
	own := add("infra", "Invented open", "next")
	plain := add("infra", "Invented plain", "")
	moved := add("secret", "Invented hidden moved", "next")
	gated := add("secret", "Invented hidden gated", "next")
	admin.want(t, "PUT", "/api/projects/secret/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "block"}}, 200)
	admin.want(t, "PATCH", fmt.Sprintf("/api/tasks/%d", gated.ID), map[string]any{"fields": map[string]any{"cf_dor": dodAdd}}, 200)

	viewer.want(t, "PATCH", fmt.Sprintf("/api/tasks/%d", plain.ID), map[string]any{"sprint": "next"}, 403)
	viewer.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{plain.ID}, "sprint": "next"}, 403)
	viewer.want(t, "POST", "/api/command", map[string]any{"ids": []any{plain.Key}, "command": "sprint next"}, 403)
	token := issueToken(t, admin, viewerID).Token
	if ok, text := mcpTool(t, srv, token, "update_task", map[string]any{"id": plain.Key, "sprint": "next"}); ok {
		t.Fatalf("MCP под наблюдателем: %s", text)
	}
	if out := admin.want(t, "GET", fmt.Sprintf("/api/tasks/%d", plain.ID), nil, 200); strings.Contains(string(out), `"next_sprint":true`) {
		t.Fatalf("отметка поставлена наблюдателем: %s", out)
	}

	unseen := func(where string, out []byte) {
		t.Helper()
		for _, s := range []string{"Invented hidden", moved.Key, gated.Key} {
			if strings.Contains(string(out), s) {
				t.Errorf("%s: видно %q: %s", where, s, out)
			}
		}
	}
	look := func() {
		t.Helper()
		for _, p := range []string{"/backlog", "/sprints", "/api/v1/issues?jql=sprint%20%3D%20next"} {
			unseen(p, lead.want(t, "GET", p, nil, 200))
		}
	}
	look()
	out := lead.want(t, "POST", "/api/sprints", map[string]any{"name": "Alpha"}, 201)
	unseen("ответ на создание", out)
	var sp nsSprint
	json.Unmarshal(out, &sp)
	if len(sp.Adopted) != 1 || sp.Adopted[0].Key != own.Key || len(sp.Skipped) != 0 {
		t.Fatalf("новый спринт: %+v", sp)
	}
	look()
	get := func(id int64) (x nsTask) {
		t.Helper()
		json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/tasks/%d", id), nil, 200), &x)
		return x
	}
	if x := get(moved.ID); x.Next || x.SprintID == nil || *x.SprintID != sp.ID {
		t.Fatalf("скрытая без прав заведшего: %+v", x)
	}
	if x := get(gated.ID); !x.Next {
		t.Fatalf("скрытая не пущенная: %+v", x)
	}
}
