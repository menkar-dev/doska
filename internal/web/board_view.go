package web

// Данные экрана доски: дорожки по эпику и исполнителю, размер карточек, панель бэклога.
// Считается на сервере, клиент только рисует.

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

// boardLane — строка доски: эпик, исполнитель или «всё остальное». Ячейки идут
// в порядке колонок, а колонки одни на всю доску.
type boardLane struct {
	Kind       string      // none | epic | assignee | uncat
	Key        string      // для data-lane
	Epic       *store.Task // дорожка эпика
	Name       string      // имя исполнителя
	Parent     int64       // родитель для «+ Add card» (эпик)
	Assignee   string      // исполнитель для «+ Add card»
	Cells      [][]card
	Cards      int
	Points     int
	DonePoints int
	DoneCards  int
}

// Header — у единственной дорожки без группировки заголовка нет.
func (l *boardLane) Header() bool { return l.Kind != "none" }

// Pct — прогресс дорожки: по очкам, а без оценок — по числу карточек.
func (l *boardLane) Pct() int {
	if l.Points > 0 {
		return l.DonePoints * 100 / l.Points
	}
	if l.Cards > 0 {
		return l.DoneCards * 100 / l.Cards
	}
	return 0
}

// boardLanes раскладывает карточки колонок по дорожкам. lanes — none, epic или
// assignee; незнакомое значение — none.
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
	// Родители карточек одним запросом. Дорожку заводит только прямой родитель-эпик; подзадача
	// под эпиком попадает в «Uncategorized».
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
	// Эпики — по номеру, исполнители — по алфавиту имени, «остальное» — внизу.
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

// boardSize — размер карточек: s, m или l; по умолчанию m.
func boardSize(v string) string {
	switch v {
	case "s", "l":
		return v
	}
	return "m"
}

// boardPref — настройка вида: параметр адреса, иначе кука tb_lanes / tb_size.
func boardPref(r *http.Request, name string) string {
	if v := r.URL.Query().Get(name); v != "" {
		return v
	}
	if c, err := r.Cookie("tb_" + name); err == nil {
		return c.Value
	}
	return ""
}

// boardLanesMode — режим дорожек из адреса.
func boardLanesMode(v string) string {
	switch v {
	case "epic", "assignee":
		return v
	}
	return "none"
}

// backlogPanel — левая панель доски: ранжированный бэклог с запросом.
type backlogPanel struct {
	Tasks   []*store.Task
	Total   int
	Points  int
	Query   string
	Error   string // отказ не из-за запроса
	Problem *jqlProblem
}

// boardBacklog читает бэклог для панели. Ошибка разбора запроса показывается в
// панели, а не роняет доску.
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

// boardPage — данные шаблона доски.
type boardPage struct {
	common
	Columns     []*column
	Lanes       []*boardLane
	LanesMode   string
	Size        string
	Panel       backlogPanel
	Workflow    *workflow.Workflow
	ShowPanel   bool // настройка проекта «Show the Backlog on the board»
	Archived    bool
	Sprint      *service.SprintDTO
	SprintNote  string
	ProjectName string
	Problem     *jqlProblem // jql доски не разобрался и не применён
}

// LaneURL — адрес этой же доски с другим режимом дорожек; остальной выбор
// (проект, спринт, запрос, размер) сохраняется.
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

// ClearJQL — адрес доски без запроса JQL.
func (p boardPage) ClearJQL() string {
	q := url.Values{}
	for k, v := range p.Query {
		if k != "jql" {
			q[k] = v
		}
	}
	return "/?" + q.Encode()
}

// NextSprint — ближайший запланированный спринт: цель «Move to Sprint N» панели выбора.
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
