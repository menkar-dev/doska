package web

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type boardColumn struct {
	key string
	add bool   // the column has "+"
	in  string // the sprint "+" puts a new issue into
}

var (
	boardColRe  = regexp.MustCompile(`(?s)<h2 class="colh[^"]*" data-col="([^"]+)".*?</h2>`)
	boardPlusRe = regexp.MustCompile(`class="plus" data-new="issue" data-status="[^"]*" data-in-sprint="([^"]*)"`)
)

func boardColumns(page string) (out []boardColumn) {
	for _, m := range boardColRe.FindAllStringSubmatch(page, -1) {
		if strings.HasPrefix(m[1], "panel:") {
			continue
		}
		c := boardColumn{key: m[1]}
		if p := boardPlusRe.FindStringSubmatch(m[0]); p != nil {
			c.add, c.in = true, p[1]
		}
		out = append(out, c)
	}
	return out
}

func columnOf(cols []boardColumn, key string) *boardColumn {
	for i := range cols {
		if cols[i].key == key {
			return &cols[i]
		}
	}
	return nil
}

func TestNoQueueBoardOfASprint(t *testing.T) {
	e := newNoQueueEnv(t)
	s1 := fmt.Sprint(e.s1)
	// nothing is in the sprint yet: its queue is on the board all the same
	for _, path := range []string{"/?project=flat", "/"} {
		c := columnOf(boardColumns(e.page(path, "")), "to_do")
		if c == nil || !c.add || c.in != s1 {
			t.Errorf("%s: To Do of an empty sprint: %+v", path, c)
		}
	}
	// a workflow no project works by brings no empty queue to the board of everybody
	spare := []map[string]any{{"key": "later", "label": "Later", "category": "backlog"}, {"key": "busy", "label": "Busy", "category": "active"},
		{"key": "over", "label": "Over", "category": "done"}}
	call(t, e.srv, "POST", "/api/v1/workflows", map[string]any{"name": "Spare", "statuses": spare, "author": "claude-test"}, 201)
	if cols := boardColumns(e.page("/", "")); columnOf(cols, "later") != nil {
		t.Errorf("a workflow of no project: %+v", cols)
	}
	cols := boardColumns(e.page("/?project=infra", ""))
	if columnOf(cols, "todo") != nil {
		t.Errorf("a workflow with a queue: the backlog column is on the board of an empty sprint: %+v", cols)
	}
	if c := columnOf(cols, "ready"); c == nil || !c.add || c.in != s1 {
		t.Errorf("a workflow with a queue: its queue: %+v", c)
	}
	// its backlog column, when chosen for the board, adds outside the sprint as before
	shown := []map[string]any{{"status": "todo", "shown": true}, {"status": "ready", "shown": true}, {"status": "in_progress", "shown": true}}
	call(t, e.srv, "PUT", "/api/v1/projects/infra/board", map[string]any{"columns": shown, "author": "claude-test"}, 200)
	if c := columnOf(boardColumns(e.page("/?project=infra", "")), "todo"); c == nil || !c.add || c.in != "" {
		t.Errorf("a workflow with a queue: the chosen backlog column: %+v", c)
	}
}

func TestNoQueueTextsNameNoQueue(t *testing.T) {
	e := newNoQueueEnv(t)
	own, other := e.issue("flat", "", false), e.issue("infra", "", false)
	back := `title="Back to Backlog; started work goes back to To Do"`
	for _, c := range []struct {
		path, lang string
		want       []string
	}{
		{"/?project=flat", "", []string{`title="Add ` + own.Key + ` to S1"`, back}},
		{"/sprints/plan?project=flat", "", []string{`hidden>Drop here to add to S1</div>`, "Joining a sprint and leaving it keep the status: To Do inside a sprint is its queue."}},
		{"/backlog?project=flat", "", []string{back}},
		{"/sprints?project=flat", "", []string{back}},
		{"/sprints/plan?project=flat", "ru", []string{"Вход в спринт и выход из него статус не меняют", `hidden>Отпустите здесь, чтобы добавить в S1</div>`}},
		{"/backlog?project=flat", "ru", []string{"начатая работа возвращается в «To Do»"}},
		// a workflow with a queue speaks as before
		{"/?project=infra", "", []string{`title="Add ` + other.Key + ` to S1 (Backlog → To Do)"`, "started work goes there through To Do"}},
		{"/sprints/plan?project=infra", "", []string{"Drop here to add to S1 · Backlog → To Do", "Joining a sprint moves Backlog → To Do"}},
	} {
		page := e.page(c.path, c.lang)
		for _, w := range c.want {
			if !strings.Contains(page, w) {
				t.Errorf("%s %s: no %q", c.path, c.lang, w)
			}
		}
		// the name a queue gets when the workflow has none
		for _, w := range []string{"→ Queue", "through Queue", "Queue →", "→ Очередь", "«Очередь»"} {
			if strings.HasSuffix(c.path, "flat") && strings.Contains(page, w) {
				t.Errorf("%s %s: %q names a queue the workflow does not have", c.path, c.lang, w)
			}
		}
	}
}

var (
	boardCardRe = regexp.MustCompile(`<article class="card[^>]*data-handle="([^"]+)" data-status="([^"]+)"`)
	panelRowRe  = regexp.MustCompile(`<div class="yt-bl-row"[^>]*data-handle="([^"]+)"`)
)

// the keys of the cards that stand in a column, and of the rows of the backlog panel
func boardCards(page, status string) (cards, panel []string) {
	for _, m := range boardCardRe.FindAllStringSubmatch(page, -1) {
		if m[2] == status {
			cards = append(cards, m[1])
		}
	}
	for _, m := range panelRowRe.FindAllStringSubmatch(page, -1) {
		panel = append(panel, m[1])
	}
	slices.Sort(cards)
	slices.Sort(panel)
	return cards, panel
}

// With no sprint chosen the board is of all sprints: To Do holds what waits in one, the panel what is in none.
func TestNoQueueBoardWithoutSprint(t *testing.T) {
	e := newNoQueueEnv(t)
	running, planned, outside := e.issue("flat", "S1", false), e.issue("flat", "S2", false), e.issue("flat", "", false)
	e.issue("flat", "", true)
	in := []string{running.Key, planned.Key}
	check := func(what, path string) {
		t.Helper()
		page := e.page(path, "")
		cards, panel := boardCards(page, "to_do")
		if !slices.Equal(cards, in) || !slices.Equal(panel, []string{outside.Key}) {
			t.Errorf("%s: To Do holds %v, the panel %v", what, cards, panel)
		}
		if c := columnOf(boardColumns(page), "to_do"); c == nil || c.add {
			t.Errorf("%s: the column: %+v", what, c)
		}
	}
	check("the project", "/?project=flat&sprint=")
	check("all projects", "/?sprint=")
	// the board is not of one sprint, so the others are not on it
	if cards, _ := boardCards(e.page("/?project=flat", ""), "to_do"); !slices.Equal(cards, []string{running.Key}) {
		t.Errorf("the board of the running sprint: %v", cards)
	}
	if cards, _ := boardCards(e.page("/?project=flat&sprint=none", ""), "to_do"); len(cards) != 0 {
		t.Errorf("outside sprints: %v", cards)
	}
	// nothing waits in a sprint: no column, as before
	e.issue("flat2", "", false)
	if cols := boardColumns(e.page("/?project=flat2&sprint=", "")); columnOf(cols, "to_do") != nil {
		t.Errorf("a project with nothing in a sprint: %+v", cols)
	}
	e.issue("infra", "S1", false)
	if cols := boardColumns(e.page("/?project=infra&sprint=", "")); columnOf(cols, "todo") != nil || columnOf(cols, "ready") == nil {
		t.Errorf("a workflow with a queue: %+v", cols)
	}
	// a card of a simple project stands in a sprint in its first column: the board of everybody does not show it, as before
	call(t, e.srv, "POST", "/api/v1/projects", map[string]any{"key": "sim", "name": "sim", "mode": "simple", "author": "claude-test"}, 201)
	card := e.issue("sim", "", false)
	nsPatch(t, e.srv, card.ID, map[string]any{"sprint": "S1"}, 200)
	e.want("a simple project", card.ID, "todo", e.s1)
	page := e.page("/?sprint=", "")
	if cards, _ := boardCards(page, "todo"); len(cards) != 0 || columnOf(boardColumns(page), "todo") != nil {
		t.Errorf("a simple project on the board of everybody: %v", cards)
	}
	// columns chosen for the board: every issue is read, and To Do still holds only what waits in a sprint
	shown := []map[string]any{{"status": "in_progress", "shown": true}, {"status": "done", "shown": true}}
	call(t, e.srv, "PUT", "/api/v1/projects/flat/board", map[string]any{"columns": shown, "author": "claude-test"}, 200)
	check("chosen columns", "/?project=flat&sprint=")
	if page := e.page("/?project=flat&sprint=", ""); strings.Contains(page, "data-hidden-issues") {
		t.Error("chosen columns: issues are counted as hidden")
	}
	// with the panel off the issues outside a sprint are hidden, those in one are not
	call(t, e.srv, "PUT", "/api/v1/projects/flat/board", map[string]any{"show_backlog": false, "author": "claude-test"}, 200)
	page = e.page("/?project=flat&sprint=", "")
	if cards, _ := boardCards(page, "to_do"); !slices.Equal(cards, in) || !strings.Contains(page, "Hidden: 1") {
		t.Errorf("the panel is off: To Do holds %v, hidden: %v", cards, regexp.MustCompile(`data-hidden-issues>.*?</p>`).FindString(page))
	}
}
