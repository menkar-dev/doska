package web

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

type boardLane struct {
	Kind       string // none | epic | assignee | uncat
	Key        string
	Epic       *store.Task
	Name       string
	Parent     int64 // родитель для «+ Add card» (эпик)
	Assignee   string
	Cells      [][]card
	Cards      int
	Points     int
	DonePoints int
	DoneCards  int
}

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

func (a *app) boardLanes(ctx context.Context, cols []*column, lanes string) []*boardLane {
	newLane := func(kind, key string) *boardLane {
		return &boardLane{Kind: kind, Key: key, Cells: make([][]card, len(cols))}
	}
	if lanes != "epic" && lanes != "assignee" {
		l := newLane("none", "")
		for i, c := range cols {
			l.Cells[i] = c.Cards
			for _, cd := range c.Cards {
				l.add(cd)
			}
		}
		return []*boardLane{l}
	}
	byKey := map[string]*boardLane{}
	// только прямой родитель-эпик; подзадача под эпиком — в «Uncategorized»
	epics := map[int64]*store.Task{}
	if lanes == "epic" {
		var ids []int64
		for _, c := range cols {
			for _, cd := range c.Cards {
				if cd.Parent != 0 {
					if _, ok := epics[cd.Parent]; !ok {
						epics[cd.Parent] = nil
						ids = append(ids, cd.Parent)
					}
				}
			}
		}
		if len(ids) > 0 {
			ts, err := a.svc.Tasks().List(ctx, store.Filter{IDs: ids})
			if err != nil {
				if !i18n.Abandoned(ctx, err) {
					log.Printf("доска: родители карточек для дорожек: %v", err)
				}
			}
			for _, t := range ts {
				if t.Type == "epic" {
					epics[t.ID] = t
				}
			}
		}
	}
	var order []*boardLane
	laneOf := func(cd card) *boardLane {
		var kind, key, name string
		var parent int64
		var epic *store.Task
		switch lanes {
		case "epic":
			if cd.Parent != 0 {
				e := epics[cd.Parent]
				if e != nil {
					kind, key, epic, parent = "epic", "e"+strconv.FormatInt(e.ID, 10), e, e.ID
				}
			}
			if kind == "" {
				kind, key = "uncat", "uncat"
			}
		default:
			if cd.Assignee != "" {
				kind, key, name = "assignee", "a:"+cd.Assignee, cd.Assignee
			} else {
				kind, key = "uncat", "uncat"
			}
		}
		l := byKey[key]
		if l == nil {
			l = newLane(kind, key)
			l.Epic, l.Parent, l.Name = epic, parent, name
			if kind == "assignee" {
				l.Assignee = name
			}
			byKey[key] = l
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
	sort.SliceStable(order, func(i, j int) bool {
		x, y := order[i], order[j]
		if (x.Kind == "uncat") != (y.Kind == "uncat") {
			return y.Kind == "uncat"
		}
		if x.Kind == "epic" {
			return x.Epic.ID < y.Epic.ID
		}
		return strings.ToLower(x.Name) < strings.ToLower(y.Name)
	})
	if len(order) == 0 { // пустая доска всё равно показывает дорожку «остальное»
		order = append(order, newLane("uncat", "uncat"))
	}
	return order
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

func boardLanesMode(v string) string {
	switch v {
	case "epic", "assignee":
		return v
	}
	return "none"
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

func (p boardPage) LaneURL(mode string) string {
	q := url.Values{}
	for k, v := range p.Query {
		q[k] = v
	}
	if mode == "none" {
		q.Set("lanes", "none")
	} else {
		q.Set("lanes", mode)
	}
	return "/?" + q.Encode()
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

type activeFilter struct {
	Label, Remove string
	JQL           bool
}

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

// Active — what narrows the board and has no lit button of its own beside "Filters"
func (p boardPage) Active() []activeFilter {
	var out []activeFilter
	add := func(key, label string) {
		out = append(out, activeFilter{Label: label, Remove: p.without(key, ""), JQL: key == "jql"})
	}
	get := p.Query.Get
	if v := get("jql"); v != "" {
		add("jql", v)
	}
	if v := get("q"); v != "" {
		add("q", "⌕ "+v)
	}
	for _, f := range p.Quick.Items {
		if !f.On || f.Pinned {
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
		add("type", store.TypeNameLang(p.Lang, v))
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

func (p boardPage) NextSprint() *service.SprintDTO {
	var best *service.SprintDTO
	for _, sp := range p.Sprints {
		if sp.State != "planned" || sp.Demo {
			continue
		}
		if best == nil || (sp.StartDate != "" && (best.StartDate == "" || sp.StartDate < best.StartDate)) {
			best = sp
		}
	}
	return best
}
