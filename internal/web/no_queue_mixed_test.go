package web

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A workflow with a queue. Its queue has the key the backlog status of noQueueFlow has.
func sharedKeyFlow(name string) map[string]any {
	return map[string]any{"name": name, "author": "claude-test", "statuses": []map[string]any{
		{"key": "later", "label": "Later", "category": "backlog"},
		{"key": "to_do", "label": "To Do", "category": "active", "queue": true},
		{"key": "in_progress", "label": "In Progress", "category": "active"},
		{"key": "done", "label": "Done", "category": "done"},
	}}
}

func (e *nqEnv) workflow(body map[string]any, projects ...string) {
	e.t.Helper()
	var wf struct{ ID int64 }
	json.Unmarshal(call(e.t, e.srv, "POST", "/api/v1/workflows", body, 201), &wf)
	for _, p := range projects {
		call(e.t, e.srv, "POST", "/api/v1/projects", map[string]any{"key": p, "name": p, "workflow_id": wf.ID, "author": "claude-test"}, 201)
	}
}

var hiddenLinkRe = regexp.MustCompile(`data-hidden-issues><a href="([^"]+)">`)

// the keys of the issues the board counts as hidden
func hiddenOnPage(t *testing.T, page string) []string {
	t.Helper()
	m := hiddenLinkRe.FindStringSubmatch(page)
	if m == nil {
		if strings.Contains(page, "data-hidden-issues") {
			t.Fatal("hidden issues are counted and not named")
		}
		return nil
	}
	u, err := url.Parse(html.UnescapeString(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	list, ok := strings.CutPrefix(u.Query().Get("jql"), "key in (")
	if !ok {
		t.Fatalf("the link of the hidden issues: %s", m[1])
	}
	keys := strings.Split(strings.TrimSuffix(list, ")"), ", ")
	slices.Sort(keys)
	return keys
}

// Two workflows share the key to_do: it is the backlog status of the one that comes first on the board of everybody
// and the queue of the other. With no sprint chosen the column is the queue's all the same.
func TestBoardOfEverybodyKeepsAQueueOfTheSameKey(t *testing.T) {
	e := newNoQueueEnv(t)
	e.workflow(sharedKeyFlow("Zeta"), "zeta")
	if c := columnOf(boardColumns(e.page("/?sprint=", "")), "to_do"); c == nil || !c.add {
		t.Errorf("nothing is in the queue yet: %+v", c)
	}
	taken, free := e.issue("zeta", "S1", false), e.issue("zeta", "", false)
	nsPatch(t, e.srv, free.ID, map[string]any{"status": "to_do"}, 200)
	e.want("the queue, in a sprint", taken.ID, "to_do", e.s1)
	e.want("the queue, in no sprint", free.ID, "to_do", 0)
	waits, outside := e.issue("flat", "S2", false), e.issue("flat", "", false)

	page := e.page("/?sprint=", "")
	cards, panel := boardCards(page, "to_do")
	want := []string{taken.Key, free.Key, waits.Key}
	slices.Sort(want)
	if !slices.Equal(cards, want) || !slices.Contains(panel, outside.Key) {
		t.Errorf("To Do holds %v, want %v; the panel %v", cards, want, panel)
	}
	if c := columnOf(boardColumns(page), "to_do"); c == nil || !c.add {
		t.Errorf("the column: %+v", c)
	}
}

type settingsColumn struct {
	Status string `json:"status"`
	Shown  bool   `json:"shown"`
	byDef  bool
}

var settingsColRe = regexp.MustCompile(`<li data-col-status="([^"]+)" data-pos="\d+" data-default="(true|false)"[^>]*>\s*<label class="sw"><input type="checkbox" data-track data-col-shown (checked)?`)

// the board columns of the project settings: what the screen sends once one of them is touched
func settingsColumns(page string) (out []settingsColumn) {
	for _, m := range settingsColRe.FindAllStringSubmatch(page, -1) {
		out = append(out, settingsColumn{Status: m[1], Shown: m[3] != "", byDef: m[2] == "true"})
	}
	return out
}

// The settings show the queue of sprints checked, and the list they send keeps it on the board. Unchecked, its issues
// are counted as hidden, but for those the panel holds.
func TestNoQueueColumnsAsTheSettingsSendThem(t *testing.T) {
	e := newNoQueueEnv(t)
	running, planned, outside := e.issue("flat", "S1", false), e.issue("flat", "S2", false), e.issue("flat", "", false)
	cols := settingsColumns(e.page("/settings/projects/flat", ""))
	at := slices.IndexFunc(cols, func(c settingsColumn) bool { return c.Status == "to_do" })
	if at < 0 || len(cols) != 5 || !cols[at].Shown || !cols[at].byDef {
		t.Fatalf("the settings of a workflow without a queue: %+v", cols)
	}
	for _, c := range settingsColumns(e.page("/settings/projects/infra", "")) {
		if c.Status == "todo" && (c.Shown || c.byDef) || c.Status == "ready" && !c.Shown {
			t.Errorf("the settings of a workflow with a queue: %+v", c)
		}
	}
	save := func() {
		t.Helper()
		call(t, e.srv, "PUT", "/api/v1/projects/flat/board", map[string]any{"columns": cols, "author": "claude-test"}, 200)
		var saved struct {
			Columns []settingsColumn `json:"columns"`
		}
		json.Unmarshal(call(t, e.srv, "GET", "/api/v1/projects/flat/board", nil, 200), &saved)
		if len(saved.Columns) != len(cols) || saved.Columns[at].Shown != cols[at].Shown {
			t.Fatalf("saved: %+v", saved.Columns)
		}
	}
	// the list as it is: a column was only moved
	save()
	page := e.page("/?project=flat", "")
	if cards, _ := boardCards(page, "to_do"); !slices.Equal(cards, []string{running.Key}) || strings.Contains(page, "data-hidden-issues") {
		t.Errorf("the board of the sprint with the columns saved: To Do holds %v", cards)
	}
	if c := columnOf(boardColumns(page), "to_do"); c == nil || !c.add || c.in != fmt.Sprint(e.s1) {
		t.Errorf("the column of the sprint with the columns saved: %+v", c)
	}
	// unchecked
	cols[at].Shown = false
	save()
	for path, want := range map[string][]string{
		"/?project=flat":         {running.Key},
		"/?project=flat&sprint=": {running.Key, planned.Key},
	} {
		page := e.page(path, "")
		cards, panel := boardCards(page, "to_do")
		slices.Sort(want)
		if hidden := hiddenOnPage(t, page); len(cards) != 0 || !slices.Equal(hidden, want) || !slices.Equal(panel, []string{outside.Key}) {
			t.Errorf("%s: To Do holds %v, hidden %v, want %v; the panel %v", path, cards, hidden, want, panel)
		}
	}
}

// Every open issue a board is of is in a column, in the backlog panel or counted as hidden. Workflows with and without
// a queue, one key of two kinds, with the columns saved and not.
func TestNoIssueIsMissingFromTheBoard(t *testing.T) {
	e := newNoQueueEnv(t)
	e.workflow(sharedKeyFlow("Zeta"), "zeta")
	type placed struct {
		key, project string
		backlog      bool  // its status is of the category backlog
		sprint       int64 // 0: in none
	}
	var all []placed
	note := func(id int64, project string) {
		t.Helper()
		got := nsGet(t, e.srv, id)
		p := placed{key: got.Key, project: project, backlog: got.Category == "backlog"}
		if got.SprintID != nil {
			p.sprint = *got.SprintID
		}
		all = append(all, p)
	}
	for _, project := range []string{"flat", "zeta", "infra"} {
		for _, sprint := range []string{"", "S1", "S2"} {
			note(e.issue(project, sprint, false).ID, project)
			note(e.issue(project, sprint, true).ID, project)
		}
	}
	queued := e.issue("zeta", "", false) // in the queue, in no sprint
	nsPatch(t, e.srv, queued.ID, map[string]any{"status": "to_do"}, 200)
	note(queued.ID, "zeta")

	const noSprint, outside = 0, -1
	type board struct {
		project string // "": of everybody
		sprint  int64  // or noSprint, outside
		panel   bool   // the backlog panel is on
	}
	check := func(what string, b board) {
		t.Helper()
		path := "/?sprint="
		switch {
		case b.sprint == outside:
			path += "none"
		case b.sprint != noSprint:
			path += fmt.Sprint(b.sprint)
		}
		if b.project != "" {
			path += "&project=" + b.project
		}
		page := e.page(path, "")
		seen := hiddenOnPage(t, page)
		for _, m := range boardCardRe.FindAllStringSubmatch(page, -1) {
			seen = append(seen, m[1])
		}
		for _, m := range panelRowRe.FindAllStringSubmatch(page, -1) {
			seen = append(seen, m[1])
		}
		for _, p := range all {
			// a board of a sprint is of its issues and, in the panel, of the backlog outside the open sprints
			inPanel := b.panel && p.backlog && p.sprint == 0
			switch {
			case b.project != "" && p.project != b.project:
			case b.sprint == outside && p.sprint != 0:
			case b.sprint > 0 && p.sprint != b.sprint && !inPanel:
			case !slices.Contains(seen, p.key):
				t.Errorf("%s, %s: %s is nowhere (backlog %v, sprint %d)", what, path, p.key, p.backlog, p.sprint)
			}
		}
	}
	boards := func(what, project string, panel bool) {
		t.Helper()
		for _, sprint := range []int64{noSprint, e.s1, e.s2, outside} {
			check(what, board{project, sprint, panel})
		}
	}
	for _, project := range []string{"", "flat", "zeta", "infra"} {
		boards("no columns saved", project, true)
	}
	// the panel is turned off only where the columns are saved: without them a board does not count what it hides
	for _, project := range []string{"flat", "zeta"} {
		cols := settingsColumns(e.page("/settings/projects/"+project, ""))
		set := func(body map[string]any) {
			t.Helper()
			body["author"] = "claude-test"
			call(t, e.srv, "PUT", "/api/v1/projects/"+project+"/board", body, 200)
		}
		for _, backlog := range []bool{true, false} {
			for i := range cols {
				if cols[i].Status == "to_do" || cols[i].Status == "later" {
					cols[i].Shown = backlog && cols[i].byDef
				}
			}
			for _, panel := range []bool{true, false} {
				set(map[string]any{"columns": cols, "show_backlog": panel})
				boards(fmt.Sprintf("columns saved, the backlog status as by default %v, the panel %v", backlog, panel), project, panel)
			}
		}
	}
	boards("columns of the projects saved", "", true)
}
