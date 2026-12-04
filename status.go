package main

import (
	"context"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Экран статуса (DOSKA-19): сводка по статусам, проектам и эпикам, матрица
// эпик × статус и списки «что ждёт»: /status, GET /api/status, MCP get_status.
// Считается по тем же задачам, что и поиск (проекты в архиве не входят); каждая
// цифра — ссылка в /search с тем же условием. «Blocked» — не статус, а маркер
// по открытым блокерам (DOSKA-60): он пересекается с остальными счётчиками.

const (
	statusListMax = 30 // строк в каждом списке
	statusDays    = 7  // окно «сделано за …»
)

// StatusCounter — крупный счётчик: сколько задач в статусе и сколько в них SP.
// У статусов категории done есть ещё «за последние 7 дней».
type StatusCounter struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Category string `json:"category,omitempty"`
	Color    string `json:"color,omitempty"`
	Marker   bool   `json:"marker,omitempty"` // Blocked: считается по связям, а не по статусу
	N        int    `json:"n"`
	SP       int    `json:"sp"`
	N7       *int   `json:"n_7d,omitempty"`
	SP7      *int   `json:"sp_7d,omitempty"`
	Href     string `json:"href"`
}

// StatusCat — число задач группы в одной категории.
type StatusCat struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	N     int    `json:"n"`
}

// StatusGroup — строка «по проектам» или «по эпикам».
type StatusGroup struct {
	Key    string      `json:"key"`
	Name   string      `json:"name"`
	Handle string      `json:"handle,omitempty"` // у эпика — ключ
	Color  string      `json:"color,omitempty"`
	Href   string      `json:"href,omitempty"`
	Total  int         `json:"total"`
	Cats   []StatusCat `json:"by_category"`
	SP     int         `json:"sp"`
	DoneSP int         `json:"sp_done"`
	Pct    int         `json:"pct"`
}

// StatusCol — столбец матрицы.
type StatusCol struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Color string `json:"color,omitempty"`
}

// MatrixCell — ячейка: сколько задач эпика в статусе; Href — поиск по ним.
type MatrixCell struct {
	N    int    `json:"n"`
	Href string `json:"href,omitempty"`
}

// MatrixRow — строка матрицы: эпик (или «без эпика»).
type MatrixRow struct {
	Handle string       `json:"handle,omitempty"`
	Name   string       `json:"name"`
	Total  int          `json:"total"`
	Cells  []MatrixCell `json:"cells"`
}

// StatusRow — строка списка: задача и давность в статусе.
type StatusRow struct {
	ID       int64    `json:"id"`
	Key      string   `json:"key"`
	Title    string   `json:"title"`
	Status   string   `json:"status"`
	Assignee string   `json:"assignee,omitempty"`
	Since    string   `json:"since"`    // когда задача стала в этот статус
	Age      string   `json:"age"`      // «3 d»
	AgeHours int      `json:"age_hours"`
	Blockers []string `json:"blocked_by,omitempty"`
	Task     *Task    `json:"-"`
}

// StatusList — список «ждёт меня», «на ревью» и т. п.
type StatusList struct {
	Key   string      `json:"key"`
	Title string      `json:"title"`
	Total int         `json:"total"`
	Href  string      `json:"href,omitempty"`
	Rows  []StatusRow `json:"rows"`
}

// StatusMatrix — эпик × статус.
type StatusMatrix struct {
	Cols []StatusCol `json:"columns"`
	Rows []MatrixRow `json:"rows"`
}

// StatusReport — весь экран.
type StatusReport struct {
	Project  string          `json:"project,omitempty"`
	Label    string          `json:"label,omitempty"`
	Total    int             `json:"total"`
	Counters []StatusCounter `json:"counters"`
	Projects []StatusGroup   `json:"projects"`
	Epics    []StatusGroup   `json:"epics"`
	Matrix   StatusMatrix    `json:"matrix"`
	Lists    []StatusList    `json:"lists"`
	At       string          `json:"at"`
}

// statusCatRank — порядок видов в счётчиках: работа, ждёт, очередь, бэклог, сделано.
var statusCatRank = map[string]int{"active": 0, "waiting": 1, queueCat: 2, "backlog": 3, "done": 4, "cancelled": 5}

var statusCatLabels = []StatusCat{
	{Key: "active", Label: "In progress"}, {Key: queueCat, Label: "Ready"}, {Key: "waiting", Label: "Waiting"},
	{Key: "backlog", Label: "Backlog"}, {Key: "done", Label: "Done"}, {Key: "cancelled", Label: "Cancelled"},
}

func statusSearch(jql string) string { return "/search?" + url.Values{"jql": {jql}}.Encode() }

// statusScope — условие JQL фильтра экрана (проект и метка), с ведущим « AND ».
func statusScope(project, label string) string {
	var b strings.Builder
	if project != "" {
		b.WriteString(" AND project = " + quoteJQL(project))
	}
	if label != "" {
		b.WriteString(" AND label = " + quoteJQL(label))
	}
	return b.String()
}

func ageText(h int) string {
	switch {
	case h < 1:
		return "<1 h"
	case h < 48:
		return strconv.Itoa(h) + " h"
	}
	return strconv.Itoa(h/24) + " d"
}

// Status строит сводку; project и label — необязательные фильтры.
func (s *Store) Status(ctx context.Context, project, label string) (*StatusReport, error) {
	project, label = strings.TrimSpace(project), strings.TrimPrefix(strings.TrimSpace(label), "#")
	tasks, err := s.List(ctx, Filter{Project: project, Tag: label, IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	now := s.now()
	rep := &StatusReport{Project: project, Label: label, Total: len(tasks), At: s.stamp(),
		Counters: []StatusCounter{}, Projects: []StatusGroup{}, Epics: []StatusGroup{}, Lists: []StatusList{}}
	scope := statusScope(project, label)

	// Статусы процессов проектов, из которых пришли задачи, — в порядке процесса.
	type stInfo struct {
		StatusCounter
		queue, waitsOwner bool
		order             int
	}
	infos := map[string]*stInfo{}
	var keys []string
	rows, err := s.db.QueryContext(ctx, `SELECT ws.key, ws.label, ws.color, ws.category, ws.queue, ws.waits_owner
		FROM workflow_statuses ws JOIN workflows w ON w.id = ws.workflow_id
		WHERE ws.workflow_id IN (SELECT workflow_id FROM projects WHERE archived_at IS NULL AND (?1 = '' OR key = ?1))
		ORDER BY w.id, ws.pos`, project)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var in stInfo
		if err := rows.Scan(&in.Key, &in.Label, &in.Color, &in.Category, &in.queue, &in.waitsOwner); err != nil {
			rows.Close()
			return nil, err
		}
		if o, ok := infos[in.Key]; ok {
			o.waitsOwner = o.waitsOwner || in.waitsOwner
			continue
		}
		cat := in.Category
		if cat == "active" && in.queue {
			cat = queueCat
		}
		in.order = statusCatRank[cat]*1000 + len(keys)
		in.Href = statusSearch("status = " + quoteJQL(in.Label) + scope)
		if in.Category == "done" {
			z := 0
			in.N7, in.SP7 = &z, ptrCount(0)
		}
		c := in
		infos[in.Key] = &c
		keys = append(keys, in.Key)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(keys, func(i, j int) bool { return infos[keys[i]].order < infos[keys[j]].order })

	owner7 := map[int64]bool{} // ждут владельца
	orows, err := s.db.QueryContext(ctx, `SELECT t.id FROM tasks t JOIN task_state st ON st.task_id = t.id
		JOIN workflow_statuses ws ON ws.workflow_id = st.workflow_id AND ws.key = t.status WHERE ws.waits_owner = 1`)
	if err != nil {
		return nil, err
	}
	for orows.Next() {
		var id int64
		if err := orows.Scan(&id); err != nil {
			orows.Close()
			return nil, err
		}
		owner7[id] = true
	}
	orows.Close()

	since := now.AddDate(0, 0, -statusDays)
	blocked := StatusCounter{Key: "blocked", Label: "Blocked", Marker: true, Href: statusSearch("is: blocked" + scope)}
	pts := func(t *Task) int {
		if t.Points != nil {
			return *t.Points
		}
		return 0
	}
	isOpen := func(t *Task) bool { return t.Category != "done" && t.Category != "cancelled" }
	for _, t := range tasks {
		in := infos[t.Status]
		if in == nil { // статус процесса, которого нет среди проектов выборки — не теряем задачу
			continue
		}
		in.N++
		in.SP += pts(t)
		if t.Category == "done" && in.N7 != nil {
			if d, err := time.Parse(timeLayout, t.DoneAt); err == nil && d.After(since) {
				*in.N7++
				*in.SP7 += pts(t)
			}
		}
		if isOpen(t) && len(t.BlockedByOpen) > 0 {
			blocked.N++
			blocked.SP += pts(t)
		}
	}
	// «Blocked» стоит сразу после ожидающих: он про то же — работа стоит.
	lastWait := -1
	for i, k := range keys {
		if infos[k].Category == "waiting" {
			lastWait = i
		}
	}
	for i, k := range keys {
		rep.Counters = append(rep.Counters, infos[k].StatusCounter)
		if i == lastWait {
			rep.Counters = append(rep.Counters, blocked)
		}
	}
	if lastWait < 0 {
		rep.Counters = append(rep.Counters, blocked)
	}

	rep.Projects = statusGroups(tasks, func(t *Task) (string, string, string, string, bool) {
		if t.Project == "" {
			return "", "No project", "", "", true
		}
		return t.Project, t.ProjectName, t.ProjectColor, statusSearch("project = " + quoteJQL(t.Project) + scopeNoProject(label)), true
	}, nil)
	if project != "" {
		rep.Projects = filterGroups(rep.Projects, func(g StatusGroup) bool { return g.Key == project })
	}

	// Эпики: прямые дети; всё остальное — «No epic».
	epicOf := map[int64]*Task{}
	for _, t := range tasks {
		if t.Type == "epic" {
			epicOf[t.ID] = t
		}
	}
	childOf := func(t *Task) *Task {
		if t.Type == "epic" {
			return nil
		}
		return epicOf[t.Parent]
	}
	rep.Epics = statusGroups(tasks, func(t *Task) (string, string, string, string, bool) {
		if t.Type == "epic" {
			return "", "", "", "", false // сам эпик — не его ребёнок
		}
		if e := childOf(t); e != nil {
			return "e" + strconv.FormatInt(e.ID, 10), e.Title, "", statusSearch("parent = " + quoteJQL(e.Handle()) + scope), true
		}
		return "none", "No epic", "", statusSearch("parent IS EMPTY AND type != epic" + scope), true
	}, func(g *StatusGroup) {
		if strings.HasPrefix(g.Key, "e") && g.Key != "none" {
			id, _ := strconv.ParseInt(g.Key[1:], 10, 64)
			if e := epicOf[id]; e != nil {
				g.Handle = e.Handle()
			}
		}
	})

	// Матрица: столбцы — статусы, в которых есть задачи эпиков.
	used := map[string]bool{}
	cells := map[string]map[string]int{} // строка → статус → N
	rowName := map[string]string{}
	rowHandle := map[string]string{}
	var rowOrder []string
	for _, t := range tasks {
		if t.Type == "epic" {
			continue
		}
		key, name, handle := "none", "No epic", ""
		if e := childOf(t); e != nil {
			key, name, handle = "e"+strconv.FormatInt(e.ID, 10), e.Title, e.Handle()
		}
		if cells[key] == nil {
			cells[key] = map[string]int{}
			rowName[key], rowHandle[key] = name, handle
			rowOrder = append(rowOrder, key)
		}
		cells[key][t.Status]++
		used[t.Status] = true
	}
	for _, k := range keys {
		if used[k] {
			in := infos[k]
			rep.Matrix.Cols = append(rep.Matrix.Cols, StatusCol{Key: k, Label: in.Label, Color: in.Color})
		}
	}
	sort.SliceStable(rowOrder, func(i, j int) bool {
		a, b := rowOrder[i], rowOrder[j]
		if (a == "none") != (b == "none") {
			return b == "none"
		}
		return rowHandle[a] < rowHandle[b]
	})
	rep.Matrix.Rows = []MatrixRow{}
	for _, rk := range rowOrder {
		row := MatrixRow{Handle: rowHandle[rk], Name: rowName[rk], Cells: []MatrixCell{}}
		for _, c := range rep.Matrix.Cols {
			n := cells[rk][c.Key]
			cell := MatrixCell{N: n}
			if n > 0 {
				base := "parent IS EMPTY AND type != epic"
				if rk != "none" {
					base = "parent = " + quoteJQL(rowHandle[rk])
				}
				cell.Href = statusSearch(base + " AND status = " + quoteJQL(c.Label) + scope)
			}
			row.Cells = append(row.Cells, cell)
			row.Total += n
		}
		rep.Matrix.Rows = append(rep.Matrix.Rows, row)
	}

	// Списки.
	lowLabel := func(t *Task) string { return strings.ToLower(t.StatusLabel) }
	isReview := func(t *Task) bool { return t.Category == "active" && strings.Contains(lowLabel(t), "review") }
	specs := []struct {
		key, title string
		in         func(*Task) bool
		jql        string
	}{
		{"owner", "Waiting for owner", func(t *Task) bool { return owner7[t.ID] && t.Category == "waiting" }, ""},
		{"device", "Waiting for device", func(t *Task) bool { return t.Category == "waiting" && !owner7[t.ID] }, "category = waiting"},
		{"review", "In review", isReview, ""},
		{"blocked", "Blocked", func(t *Task) bool { return isOpen(t) && len(t.BlockedByOpen) > 0 }, "is: blocked"},
		{"progress", "In progress", func(t *Task) bool { return t.Category == "active" && !t.Queue && !isReview(t) }, ""},
	}
	var shown []*Task
	picked := make([][]*Task, len(specs))
	for i, sp := range specs {
		for _, t := range tasks {
			if sp.in(t) {
				picked[i] = append(picked[i], t)
			}
		}
		// Дольше всех стоящие — сверху: порядок задаёт давность, её считаем ниже.
		shown = append(shown, picked[i]...)
	}
	at, err := s.statusSince(ctx, shown)
	if err != nil {
		return nil, err
	}
	for i, sp := range specs {
		l := StatusList{Key: sp.key, Title: sp.title, Total: len(picked[i]), Rows: []StatusRow{}}
		for _, t := range picked[i] {
			st := at[t.ID]
			if st == "" {
				st = t.CreatedAt
			}
			h := 0
			if d, err := time.Parse(timeLayout, st); err == nil {
				h = int(now.Sub(d) / time.Hour)
				if h < 0 {
					h = 0
				}
			}
			l.Rows = append(l.Rows, StatusRow{ID: t.ID, Key: t.Handle(), Title: t.Title, Status: t.StatusLabel, Assignee: t.Assignee,
				Since: st, Age: ageText(h), AgeHours: h, Blockers: t.BlockedByOpen, Task: t})
		}
		sort.SliceStable(l.Rows, func(a, b int) bool { return l.Rows[a].AgeHours > l.Rows[b].AgeHours })
		if len(l.Rows) > statusListMax {
			l.Rows = l.Rows[:statusListMax]
		}
		switch sp.key {
		case "owner", "review", "progress":
			if len(picked[i]) > 0 {
				l.Href = statusSearch("status = " + quoteJQL(picked[i][0].StatusLabel) + scope)
			}
		default:
			if sp.jql != "" {
				l.Href = statusSearch(sp.jql + scope)
			}
		}
		rep.Lists = append(rep.Lists, l)
	}
	return rep, nil
}

func scopeNoProject(label string) string {
	if label == "" {
		return ""
	}
	return " AND label = " + quoteJQL(label)
}

func filterGroups(gs []StatusGroup, keep func(StatusGroup) bool) []StatusGroup {
	out := gs[:0]
	for _, g := range gs {
		if keep(g) {
			out = append(out, g)
		}
	}
	return out
}

// statusSince — когда задачи в последний раз сменили статус: по журналу событий.
func (s *Store) statusSince(ctx context.Context, ts []*Task) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ts) == 0 {
		return out, nil
	}
	seen := map[int64]bool{}
	var args []any
	var ph []string
	for _, t := range ts {
		if !seen[t.ID] {
			seen[t.ID] = true
			args = append(args, t.ID)
			ph = append(ph, "?")
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, MAX(at) FROM entries WHERE kind = 'event' AND text LIKE 'Статус «%'
		AND task_id IN (`+strings.Join(ph, ",")+`) GROUP BY task_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// statusGroups группирует задачи: of возвращает ключ, имя, цвет и ссылку группы
// (ok=false — задачу не считать). Доля — SP сделано / SP всего без отменённых,
// а если оценок нет — число сделанных / число неотменённых.
func statusGroups(tasks []*Task, of func(*Task) (key, name, color, href string, ok bool), fix func(*StatusGroup)) []StatusGroup {
	byKey := map[string]*StatusGroup{}
	counts := map[string]map[string]int{}
	live := map[string]int{}
	done := map[string]int{}
	var order []string
	for _, t := range tasks {
		key, name, color, href, ok := of(t)
		if !ok {
			continue
		}
		g := byKey[key]
		if g == nil {
			g = &StatusGroup{Key: key, Name: name, Color: color, Href: href}
			byKey[key] = g
			counts[key] = map[string]int{}
			order = append(order, key)
		}
		g.Total++
		k := dashKey(t)
		counts[key][k]++
		if t.Category != "cancelled" {
			live[key]++
			if t.Points != nil {
				g.SP += *t.Points
			}
			if t.Category == "done" {
				done[key]++
				if t.Points != nil {
					g.DoneSP += *t.Points
				}
			}
		}
	}
	out := make([]StatusGroup, 0, len(order))
	for _, key := range order {
		g := byKey[key]
		for _, c := range statusCatLabels {
			g.Cats = append(g.Cats, StatusCat{Key: c.Key, Label: c.Label, N: counts[key][c.Key]})
		}
		switch {
		case g.SP > 0:
			g.Pct = g.DoneSP * 100 / g.SP
		case live[key] > 0:
			g.Pct = done[key] * 100 / live[key]
		}
		if fix != nil {
			fix(g)
		}
		out = append(out, *g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Key == "none" || a.Key == "") != (b.Key == "none" || b.Key == "") {
			return b.Key == "none" || b.Key == ""
		}
		if a.Handle != b.Handle {
			return a.Handle < b.Handle
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out
}
