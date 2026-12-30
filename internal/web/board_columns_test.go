package web

import (
	"encoding/json"
	"html"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/workflow"
)

func TestBoardColumnsSetting(t *testing.T) {
	_, srv := checklistBoard(t)
	var wf workflow.Workflow
	if err := json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/workflow", nil, 200), &wf); err != nil {
		t.Fatal(err)
	}
	byCat := map[string]string{}
	for _, s := range wf.Statuses {
		if _, ok := byCat[s.Category]; !ok {
			byCat[s.Category] = s.Key
		}
	}
	active, done := byCat["active"], byCat["done"]
	url := "/api/projects/alpha/board"
	put := func(cols any, code int) string {
		return string(call(t, srv, "PUT", url, map[string]any{"columns": cols, "author": "t"}, code))
	}
	col := func(k string, shown bool) map[string]any { return map[string]any{"status": k, "shown": shown} }
	if v := string(call(t, srv, "GET", url, nil, 200)); strings.Contains(v, `"columns"`) {
		t.Fatalf("default: %s", v)
	}
	put([]any{col("nope", true)}, 400)
	put([]any{col(active, true), col(active, false)}, 400)
	put([]any{col(active, false)}, 400)
	put("x", 400)
	want := `"columns":[{"status":"` + done + `","shown":true},{"status":"` + active + `","shown":false}]`
	put([]any{col(done, true), col(active, false)}, 200)
	if v := string(call(t, srv, "GET", url, nil, 200)); !strings.Contains(v, want) {
		t.Fatalf("after PUT: %s", v)
	}
	// another setting leaves the columns alone
	call(t, srv, "PUT", url, map[string]any{"collapse_groups": true, "author": "t"}, 200)
	if v := string(call(t, srv, "GET", url, nil, 200)); !strings.Contains(v, want) {
		t.Fatalf("columns lost: %s", v)
	}

	task := newIssue(t, srv, map[string]any{"title": "Out of sight", "project": "alpha", "status": active})
	get := func(path string) string { return html.UnescapeString(string(call(t, srv, "GET", path, nil, 200))) }
	page := get("/?project=alpha&sprint=")
	if strings.Contains(page, `data-col="`+active+`"`) || !strings.Contains(page, "Hidden: 1") || !strings.Contains(page, "key+in+%28"+task.Key) {
		t.Fatalf("hidden column: %s", page)
	}
	if d, a := strings.Index(page, `data-col="`+done+`"`), strings.Index(page, `data-backlog-panel`); d < 0 || a < 0 {
		t.Fatal("done column and the panel")
	}
	// several projects at once keep the default
	if all := get("/?sprint="); !strings.Contains(all, `data-col="`+active+`"`) || strings.Contains(all, "Hidden: ") {
		t.Fatal("all projects")
	}
	if set := get("/settings/projects/alpha"); !strings.Contains(set, `data-col-status="`+active+`"`) {
		t.Fatal("settings list")
	}

	put(nil, 200)
	if page := get("/?project=alpha&sprint="); !strings.Contains(page, `data-col="`+active+`"`) || strings.Contains(page, "Hidden: ") {
		t.Fatal("after reset")
	}

	// backlog as a column replaces the side panel
	back := byCat["backlog"]
	put([]any{col(back, true)}, 200)
	if page := get("/?project=alpha&sprint="); !strings.Contains(page, `data-col="`+back+`"`) || strings.Contains(page, `data-backlog-panel`) {
		t.Fatal("backlog column")
	}

	// a chosen column stays on the sprint board even when empty; the panel stays there too
	var sprint service.SprintDTO
	if err := json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint S", "author": "t"}, 201), &sprint); err != nil {
		t.Fatal(err)
	}
	onSprint := "/?project=alpha&sprint=" + strconv.FormatInt(sprint.ID, 10)
	put([]any{col(byCat["backlog"], true), col(active, true)}, 200)
	page = get(onSprint)
	if !strings.Contains(page, `data-col="`+byCat["backlog"]+`"`) || !strings.Contains(page, `data-col="`+active+`"`) ||
		!strings.Contains(page, `data-backlog-panel`) {
		t.Fatal("chosen columns on a sprint board")
	}
	put(nil, 200)
	if strings.Contains(get(onSprint), `data-col="`+byCat["backlog"]+`"`) {
		t.Fatal("without a setting an empty backlog column is dropped")
	}
}

func newIssue(t *testing.T, srv *httptest.Server, body map[string]any) service.TaskDTO {
	t.Helper()
	status := body["status"]
	delete(body, "status")
	var task service.TaskDTO
	if err := json.Unmarshal(call(t, srv, "POST", "/api/tasks", body, 201), &task); err != nil {
		t.Fatal(err)
	}
	if status != nil && status != task.Status {
		call(t, srv, "PATCH", "/api/tasks/"+strconv.FormatInt(task.ID, 10), map[string]any{"status": status}, 200)
	}
	return task
}

func boardPageOf(t *testing.T, srv *httptest.Server, path string) string {
	t.Helper()
	return html.UnescapeString(string(call(t, srv, "GET", path, nil, 200)))
}

func statusByCategory(t *testing.T, srv *httptest.Server, project string) map[string]string {
	t.Helper()
	var wf workflow.Workflow
	if err := json.Unmarshal(call(t, srv, "GET", "/api/projects/"+project+"/workflow", nil, 200), &wf); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range wf.Statuses {
		if _, ok := out[s.Category]; !ok {
			out[s.Category] = s.Key
		}
	}
	return out
}

func putColumns(t *testing.T, srv *httptest.Server, project string, code int, shownHidden ...any) {
	t.Helper()
	var cols []any
	for i := 0; i < len(shownHidden); i += 2 {
		cols = append(cols, map[string]any{"status": shownHidden[i], "shown": shownHidden[i+1]})
	}
	call(t, srv, "PUT", "/api/projects/"+project+"/board", map[string]any{"columns": cols, "author": "t"}, code)
}

func TestBoardColumnsUnlistedBacklogIsCounted(t *testing.T) {
	_, srv := checklistBoard(t)
	by := statusByCategory(t, srv, "alpha")
	newIssue(t, srv, map[string]any{"title": "Later", "project": "alpha", "status": by["backlog"]})
	putColumns(t, srv, "alpha", 200, by["active"], true)
	if page := boardPageOf(t, srv, "/?project=alpha&sprint="); strings.Contains(page, "Hidden: ") {
		t.Fatal("the backlog is in the side panel")
	}
	call(t, srv, "PUT", "/api/projects/alpha/board", map[string]any{"show_backlog": false, "author": "t"}, 200)
	if page := boardPageOf(t, srv, "/?project=alpha&sprint="); !strings.Contains(page, "Hidden: 1") {
		t.Fatal("no panel and no column: the issue must be counted")
	}
}

func TestBoardColumnsHiddenCountFollowsFilterAndSprint(t *testing.T) {
	_, srv := checklistBoard(t)
	by := statusByCategory(t, srv, "alpha")
	var sprint service.SprintDTO
	if err := json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint F", "author": "t"}, 201), &sprint); err != nil {
		t.Fatal(err)
	}
	for _, in := range []struct {
		kind string
		in   bool
	}{{"task", true}, {"bug", true}, {"bug", false}} {
		body := map[string]any{"title": "x " + in.kind, "project": "alpha", "status": by["active"], "type": in.kind}
		if in.in {
			body["sprint"] = sprint.ID
		}
		newIssue(t, srv, body)
	}
	putColumns(t, srv, "alpha", 200, by["done"], true, by["active"], false)
	id := strconv.FormatInt(sprint.ID, 10)
	for path, want := range map[string]string{
		"/?project=alpha&sprint=":                    "Hidden: 3",
		"/?project=alpha&sprint=" + id:               "Hidden: 2",
		"/?project=alpha&sprint=" + id + "&type=bug": "Hidden: 1",
	} {
		if page := boardPageOf(t, srv, path); !strings.Contains(page, want) {
			t.Errorf("%s: want %s", path, want)
		}
	}
}

func TestBoardColumnsFollowRenamedKeys(t *testing.T) {
	_, srv := checklistBoard(t)
	by := statusByCategory(t, srv, "alpha")
	active, done := by["active"], by["done"]
	putColumns(t, srv, "alpha", 200, done, true, active, false)
	var wf workflow.Workflow
	if err := json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/workflow", nil, 200), &wf); err != nil {
		t.Fatal(err)
	}
	url := "/api/v1/workflows/" + strconv.FormatInt(wf.ID, 10)
	rename := func(keys map[string]string) {
		var w struct {
			Name        string              `json:"name"`
			Statuses    []map[string]any    `json:"statuses"`
			Transitions []map[string]string `json:"transitions"`
		}
		if err := json.Unmarshal(call(t, srv, "GET", url, nil, 200), &w); err != nil {
			t.Fatal(err)
		}
		to := func(k string) string {
			if n, ok := keys[k]; ok {
				return n
			}
			return k
		}
		for _, s := range w.Statuses {
			s["key"] = to(s["key"].(string))
		}
		for _, tr := range w.Transitions {
			tr["from"], tr["to"] = to(tr["from"]), to(tr["to"])
		}
		call(t, srv, "PUT", url, w, 200)
	}
	columns := func(want string) {
		t.Helper()
		if v := string(call(t, srv, "GET", "/api/projects/alpha/board", nil, 200)); !strings.Contains(v, want) {
			t.Fatalf("want %s in %s", want, v)
		}
	}
	pair := func(first, second string) string {
		return `"columns":[{"status":"` + first + `","shown":true},{"status":"` + second + `","shown":false}]`
	}
	rename(map[string]string{active: done, done: active})
	columns(pair(active, done))
	rename(map[string]string{active: "renamed_key"})
	columns(pair("renamed_key", done))
}

func TestBoardColumnsAndSimpleMode(t *testing.T) {
	_, srv := checklistBoard(t)
	by := statusByCategory(t, srv, "alpha")
	active, done := by["active"], by["done"]
	putColumns(t, srv, "alpha", 200, done, true, active, false)
	saved := `"columns":[{"status":"` + done + `","shown":true},{"status":"` + active + `","shown":false}]`
	call(t, srv, "PUT", "/api/v1/projects/alpha/mode", map[string]any{"mode": "simple", "author": "t"}, 200)
	putColumns(t, srv, "alpha", 400, active, true)
	call(t, srv, "PUT", "/api/v1/projects/alpha/board", map[string]any{"columns": nil, "author": "t"}, 400)
	if page := boardPageOf(t, srv, "/?project=alpha"); !strings.Contains(page, `data-col="`+active+`"`) {
		t.Fatal("a simple board ignores the saved setting")
	}
	if set := boardPageOf(t, srv, "/settings/projects/alpha"); strings.Contains(set, "data-col-status") {
		t.Fatal("no section for a simple project")
	}
	call(t, srv, "PUT", "/api/v1/projects/alpha/mode", map[string]any{"mode": "full", "author": "t"}, 200)
	if v := string(call(t, srv, "GET", "/api/projects/alpha/board", nil, 200)); !strings.Contains(v, saved) {
		t.Fatalf("back to full: %s", v)
	}
}

func TestBoardColumnsNeedAdministrator(t *testing.T) {
	srv, _, admin, grant := rightsBoard(t)
	token, _ := agentWithRole(t, srv, admin, "bot-cols", "crew")
	grant()
	body := map[string]any{"columns": []any{map[string]any{"status": columnsOf(t, admin, "infra")[0], "shown": true}}}
	if code, out := withToken(t, srv, token, "PUT", "/api/v1/projects/infra/board", body); code != 403 {
		t.Fatalf("not an administrator: %d %s", code, out)
	}
	admin.want(t, "PUT", "/api/v1/projects/infra/board", body, 200)
}

// A full board takes new cards where work waits, though the workflow would let them further.
func TestFullBoardAddsOnlyToWaitingWork(t *testing.T) {
	_, srv := checklistBoard(t)
	var sprint service.SprintDTO
	if err := json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "Sprint P", "author": "t"}, 201), &sprint); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(sprint.ID, 10)
	plus := regexp.MustCompile(`class="plus" data-new="issue" data-status="([^"]+)" data-in-sprint="([^"]*)"`)
	added := func(path string) string {
		var out []string
		for _, m := range plus.FindAllStringSubmatch(boardPageOf(t, srv, path), -1) {
			out = append(out, m[1]+"@"+m[2])
		}
		return strings.Join(out, " ")
	}
	for path, want := range map[string]string{
		"/?project=alpha&sprint=" + id: "ready@" + id,
		"/?project=alpha&sprint=":      "ready@",
		"/?sprint=" + id:               "ready@" + id,
	} {
		if got := added(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	back := statusByCategory(t, srv, "alpha")["backlog"]
	putColumns(t, srv, "alpha", 200, back, true, "ready", true)
	if got, want := added("/?project=alpha&sprint="+id), back+"@ ready@"+id; got != want {
		t.Errorf("backlog as a column: %q, want %q", got, want)
	}
}
