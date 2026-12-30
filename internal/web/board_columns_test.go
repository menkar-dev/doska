package web

import (
	"context"
	"encoding/json"
	"html"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

func TestBoardColumnsSetting(t *testing.T) {
	st, srv := checklistBoard(t)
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

	var task service.TaskDTO
	if err := json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Out of sight", "project": "alpha", "status": active}, 201), &task); err != nil {
		t.Fatal(err)
	}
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

	// a simple project ignores the setting and shows no section
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "gamma", Author: "t", Mode: "simple"}); err != nil {
		t.Fatal(err)
	}
	if set := get("/settings/projects/gamma"); strings.Contains(set, "data-col-status") {
		t.Fatal("simple project")
	}
}
