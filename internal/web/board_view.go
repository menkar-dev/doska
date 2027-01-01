package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

type boardLane struct {
	groupValue        // Kind: none without grouping, uncat for the lane without a value
	NoValue    string // the message of that lane
	Parent     int64  // родитель для «+ Add card» (эпик)
	Assignee   string
	Cells      [][]card
	Cards      int
	Points     int
	DonePoints int
	DoneCards  int
	Folded     bool // all done while another lane is not: comes folded
}

func (l *boardLane) done() bool { return l.Cards > 0 && l.DoneCards == l.Cards }

func (l *boardLane) Header() bool { return l.Kind != "none" }

// по очкам, а без оценок — по числу карточек
func (l *boardLane) Pct() int {
	if l.Points > 0 {
		return l.DonePoints * 100 / l.Points
	}
	if l.Cards > 0 {
		return l.DoneCards * 100 / l.Cards
	}
	return 0
}

func (a *app) boardLanes(ctx context.Context, cols []*column, by *grouping) []*boardLane {
	newLane := func(v groupValue) *boardLane {
		return &boardLane{groupValue: v, Cells: make([][]card, len(cols))}
	}
	if by == nil {
		l := newLane(groupValue{Kind: "none"})
		for i, c := range cols {
			l.Cells[i] = c.Cards
			for _, cd := range c.Cards {
				l.add(cd)
			}
		}
		return []*boardLane{l}
	}
	var tasks []*store.Task
	for _, c := range cols {
		for _, cd := range c.Cards {
			tasks = append(tasks, cd.Task)
		}
	}
	of := by.read(a, ctx, tasks)
	byKey := map[string]*boardLane{}
	var order []*boardLane
	laneOf := func(cd card) *boardLane {
		v := of(cd.Task)
		if v.Kind == "none" {
			v.Kind, v.Key = "uncat", "uncat"
		} else if v.Kind == "epic" {
			v.rank = "" // lanes of epics go by their number, groups of lists by rank
		}
		l := byKey[v.Key]
		if l == nil {
			l = newLane(v)
			l.NoValue = by.noneLane
			if v.Epic != nil {
				l.Parent = v.Epic.ID
			}
			if v.Kind == "assignee" {
				l.Assignee = v.Name
			}
			byKey[v.Key] = l
			order = append(order, l)
		}
		return l
	}
	for i, c := range cols {
		for _, cd := range c.Cards {
			l := laneOf(cd)
			l.Cells[i] = append(l.Cells[i], cd)
			l.add(cd)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].before(order[j].groupValue) })
	if slices.ContainsFunc(order, func(l *boardLane) bool { return !l.done() }) {
		for _, l := range order {
			l.Folded = l.done()
		}
	}
	if len(order) == 0 { // пустая доска всё равно показывает дорожку «остальное»
		l := newLane(groupValue{Kind: "uncat", Key: "uncat"})
		l.NoValue = by.noneLane
		order = append(order, l)
	}
	return order
}

// AddsHere: the window of a new issue takes no own field and no release from a lane.
func (l *boardLane) AddsHere() bool {
	return l.Kind != "option" && l.Kind != "user" && l.Kind != "release"
}

// Of a lane by kind: what the new issue starts with.
func (l *boardLane) Starts(kind string) string {
	if l.Kind != kind {
		return ""
	}
	return l.Name
}

func (l *boardLane) ProjectKey() string {
	key, _ := strings.CutPrefix(l.Key, "pr:")
	return key
}

func (l *boardLane) add(cd card) {
	l.Cards++
	if cd.Points != nil {
		l.Points += *cd.Points
		if cd.Category == "done" {
			l.DonePoints += *cd.Points
		}
	}
	if cd.Category == "done" {
		l.DoneCards++
	}
}

func boardSize(v string) string {
	switch v {
	case "s", "l":
		return v
	}
	return "m"
}

func boardPref(r *http.Request, name string) string {
	if v := r.URL.Query().Get(name); v != "" {
		return v
	}
	if c, err := r.Cookie("tb_" + name); err == nil {
		return c.Value
	}
	return ""
}

type backlogPanel struct {
	Tasks   []*store.Task
	Total   int
	Points  int
	Query   string
	Error   string // отказ не из-за запроса
	Problem *jqlProblem
}

// ошибка разбора показывается в панели, а не роняет доску
func (a *app) boardBacklog(r *http.Request, f store.Filter, q string) backlogPanel {
	p := backlogPanel{Query: q}
	bf := store.Filter{Backlog: true, Project: f.Project, ArchivedProject: f.ArchivedProject, JQL: q, Sort: "rank"}
	tasks, err := a.svc.Tasks().List(r.Context(), bf)
	if err != nil {
		logFailure(r, i18n.ErrCode(err), err)
		if q != "" && i18n.ErrCode(err) == http.StatusBadRequest {
			p.Problem = a.jqlProblem(r, "bq", q)
		}
		if p.Problem == nil {
			p.Error = i18n.ErrText(langOf(r), err)
		}
		bf.JQL = ""
		tasks, _ = a.svc.Tasks().List(r.Context(), bf)
	}
	for _, t := range tasks {
		if t.Points != nil {
			p.Points += *t.Points
		}
	}
	p.Total = len(tasks)
	if len(tasks) > 60 {
		tasks = tasks[:60]
	}
	p.Tasks = tasks
	return p
}

type boardPage struct {
	common
	Columns     []*column
	Lanes       []*boardLane
	LanesMode   string
	Size        string
	Panel       backlogPanel
	Workflow    *workflow.Workflow
	ShowPanel   bool // настройка «Show the Backlog on the board»
	Archived    bool
	Sprint      *service.SprintDTO
	SprintNote  string
	ProjectName string
	Problem     *jqlProblem // jql доски не разобрался и не применён
	Quick       quickBar
	Shown       int // карточек на доске
	Hidden      int // issues of hidden columns
	HiddenURL   string
	Simple      *simpleView // the board of a simple project
}

func (p boardPage) ClearJQL() string {
	q := url.Values{}
	for k, v := range p.Query {
		if k != "jql" {
			q[k] = v
		}
	}
	return "/?" + q.Encode()
}

// Empty — the column is drawn as a strip; a board with no cards at all keeps its columns
func (p boardPage) Empty(c *column) bool {
	if len(c.Cards) > 0 {
		return false
	}
	for _, x := range p.Columns {
		if len(x.Cards) > 0 {
			return true
		}
	}
	return false
}

// FewOpen — one or two open columns do not take the whole width
func (p boardPage) FewOpen() bool {
	open := 0
	for _, c := range p.Columns {
		if !p.Empty(c) {
			open++
		}
	}
	return open <= 2
}

type activeFilter struct{ Label, Remove string }

func (p boardPage) without(key, value string) string {
	q := url.Values{}
	for k, v := range p.Query {
		if k != key {
			q[k] = v
		}
	}
	if value != "" {
		q.Set(key, value)
	}
	return "/?" + q.Encode()
}

// Active — what narrows the board and is not in sight otherwise: the query is in its field, a pinned filter is lit
func (p boardPage) Active() []activeFilter {
	var out []activeFilter
	add := func(key, label string) {
		out = append(out, activeFilter{Label: label, Remove: p.without(key, "")})
	}
	get := p.Query.Get
	if v := get("q"); v != "" {
		add("q", "⌕ "+v)
	}
	for _, f := range p.Quick.Items {
		if !f.On {
			continue
		}
		var rest []string
		for _, id := range strings.Split(p.Quick.Value, ",") {
			if id != f.ID {
				rest = append(rest, id)
			}
		}
		out = append(out, activeFilter{Label: f.Name, Remove: p.without("qf", strings.Join(rest, ","))})
	}
	if v := get("type"); v != "" {
		add("type", p.Types.Name(p.Lang, v))
	}
	if v := get("tag"); v != "" {
		name := v
		for _, l := range p.Labels {
			if l.Key == v {
				name = l.Name
			}
		}
		add("tag", "#"+name)
	}
	if v := get("fix_version"); v != "" {
		name := v
		if v == "none" {
			name = p.Tr("brd.no_release")
		}
		for _, x := range p.Versions {
			if strconv.FormatInt(x.ID, 10) == v {
				name = x.Name
			}
		}
		add("fix_version", name)
	}
	if v := get("assignee"); v != "" {
		switch v {
		case "mine":
			v = p.Tr("brd.mine")
		case "agents":
			v = p.Tr("brd.agents")
		case "none":
			v = p.Tr("brd.unassigned")
		}
		add("assignee", v)
	}
	for _, x := range [][2]string{{"blocked", "blk.name"}, {"archived", "brd.archived_tasks"}, {"archived_projects", "brd.archived_projects"}} {
		if get(x[0]) != "" {
			add(x[0], p.Tr(x[1]))
		}
	}
	return out
}
