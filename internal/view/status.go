package view

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Экран статуса: сводка по статусам, проектам и эпикам, матрица эпик × статус и
// списки «что ждёт»: /status, GET /api/status, MCP get_status. «Blocked» — не
// статус, а маркер по открытым блокерам: он пересекается с остальными счётчиками.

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

// Имена групп «без проекта» и «без эпика» в данных отчёта (JSON, MCP) — английские; страница
// подменяет их по языку через grpName.
const (
	NoProjectName = "No project"
	NoEpicName    = "No epic"
)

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
	ID       int64       `json:"id"`
	Key      string      `json:"key"`
	Title    string      `json:"title"`
	Status   string      `json:"status"`
	Assignee string      `json:"assignee,omitempty"`
	Since    string      `json:"since"` // когда задача стала в этот статус
	Age      string      `json:"age"`   // «3 d»
	AgeHours int         `json:"age_hours"`
	Blockers []string    `json:"blocked_by,omitempty"`
	Task     *store.Task `json:"-"`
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

// StatusCatLabels — виды счётчиков группы: ключ и ключ подписи в каталоге.
var StatusCatLabels = []struct{ Key, I18n string }{
	{"active", "st.cat.active"}, {queueCat, "st.cat.queue"}, {"waiting", "st.cat.waiting"},
	{"backlog", "st.cat.backlog"}, {"done", "st.cat.done"}, {"cancelled", "st.cat.cancelled"},
}

func statusSearch(jql string) string { return "/search?" + url.Values{"jql": {jql}}.Encode() }

// statusScope — условие JQL фильтра экрана (проект и метка), с ведущим « AND ».
func statusScope(project, label string) string {
	var b strings.Builder
	if project != "" {
		b.WriteString(" AND project = " + jql.QuoteJQL(project))
	}
	if label != "" {
		b.WriteString(" AND label = " + jql.QuoteJQL(label))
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
func Status(ctx context.Context, s *store.Store, project, label string) (*StatusReport, error) {
	project, label = strings.TrimSpace(project), strings.TrimPrefix(strings.TrimSpace(label), "#")
	tasks, err := s.List(ctx, store.Filter{Project: project, Tag: label, IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	now := s.Now()
	rep := &StatusReport{Project: project, Label: label, Total: len(tasks), At: s.Stamp(),
		Counters: []StatusCounter{}, Projects: []StatusGroup{}, Epics: []StatusGroup{}, Lists: []StatusList{}}
	scope := statusScope(project, label)

	// Статусы процессов проектов, из которых пришли задачи, — в порядке процесса. Один ключ в двух
	// процессах сливается в запись первого.
	type stInfo struct {
		StatusCounter
		queue, waitsOwner bool
		order             int
	}
	infos := map[string]*stInfo{}
	var keys []string
	rows, err := s.DB.QueryContext(ctx, `SELECT ws.key, ws.label, ws.color, ws.category, ws.queue, ws.waits_owner
		FROM workflow_statuses ws JOIN workflows w ON w.id = ws.workflow_id
		WHERE ws.workflow_id IN (SELECT workflow_id FROM projects WHERE (?1 = '' AND archived_at IS NULL) OR key = ?1)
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
		in.Href = statusSearch("status = " + jql.QuoteJQL(in.Label) + scope)
		if in.Category == "done" {
			z := 0
			in.N7, in.SP7 = &z, jql.PtrCount(0)
		}
		c := in
		infos[in.Key] = &c
		keys = append(keys, in.Key)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Задача со статусом вне собранных процессов (без проекта, проект в архиве
	// без ?project=) не пропадает: запись заводим из самой задачи.
	for _, t := range tasks {
		if infos[t.Status] != nil {
			continue
		}
		in := stInfo{queue: t.Queue}
		// Флаг «ждёт владельца» у задачи не хранится: берём его у статуса процесса её проекта.
		err := s.DB.QueryRowContext(ctx, `SELECT ws.waits_owner FROM workflow_statuses ws
			WHERE ws.key = ? AND ws.workflow_id = COALESCE((SELECT workflow_id FROM projects WHERE key = ?), (SELECT id FROM workflows WHERE is_default = 1))`,
			t.Status, t.Project).Scan(&in.waitsOwner)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		in.Key, in.Label, in.Category, in.Color = t.Status, t.StatusLabel, t.Category, t.StatusColor
		if in.Label == "" {
			in.Label = t.Status
		}
		cat := in.Category
		if cat == "active" && in.queue {
			cat = queueCat
		}
		in.order = statusCatRank[cat]*1000 + len(keys)
		in.Href = statusSearch("status = " + jql.QuoteJQL(in.Label) + scope)
		if in.Category == "done" {
			z := 0
			in.N7, in.SP7 = &z, jql.PtrCount(0)
		}
		c := in
		infos[in.Key] = &c
		keys = append(keys, in.Key)
	}
	sort.SliceStable(keys, func(i, j int) bool { return infos[keys[i]].order < infos[keys[j]].order })

	since := now.AddDate(0, 0, -statusDays)
	blocked := StatusCounter{Key: "blocked", Label: i18n.Tr(i18n.DefaultLng, "st.cat.blocked"), Marker: true, Href: statusSearch(blockedJQL + scope)}
	pts := func(t *store.Task) int {
		if t.Points != nil {
			return *t.Points
		}
		return 0
	}
	// Ссылка ищет по подписи, а jqlStatus берёт все ключи с той же подписью: число
	// складывается из тех же ключей, иначе оно расходится с результатом поиска.
	feeds := map[string][]string{}
	var wsKey, wsLabel []string
	lrows, err := s.DB.QueryContext(ctx, `SELECT key, label FROM workflow_statuses`)
	if err != nil {
		return nil, err
	}
	for lrows.Next() {
		var k, l string
		if err := lrows.Scan(&k, &l); err != nil {
			lrows.Close()
			return nil, err
		}
		wsKey, wsLabel = append(wsKey, k), append(wsLabel, strings.ToLower(l))
	}
	lrows.Close()
	if err := lrows.Err(); err != nil {
		return nil, err
	}
	for _, k := range keys {
		low := strings.ToLower(infos[k].Label)
		set := []string{k}
		for i := range wsKey {
			if (wsKey[i] == infos[k].Label || wsLabel[i] == low) && !slices.Contains(set, wsKey[i]) {
				set = append(set, wsKey[i])
			}
		}
		for _, sk := range set {
			feeds[sk] = append(feeds[sk], k)
		}
	}
	for _, t := range tasks {
		for _, k := range feeds[t.Status] {
			in := infos[k]
			in.N++
			in.SP += pts(t)
			if t.Category == "done" && in.N7 != nil {
				if d, err := time.Parse(store.TimeLayout, t.DoneAt); err == nil && d.After(since) {
					*in.N7++
					*in.SP7 += pts(t)
				}
			}
		}
		if isBlockedOpen(t) {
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

	rep.Projects = statusGroups(tasks, func(t *store.Task) (string, string, string, string, bool) {
		if t.Project == "" {
			return "", NoProjectName, "", "", true
		}
		return t.Project, t.ProjectName, t.ProjectColor, statusSearch("project = " + jql.QuoteJQL(t.Project) + scopeNoProject(label)), true
	}, nil)
	if project != "" {
		rep.Projects = filterGroups(rep.Projects, func(g StatusGroup) bool { return g.Key == project })
	}

	// Эпики: прямые дети; всё остальное — «No epic». Эпики-родители грузим отдельно: фильтр по
	// метке или проекту их убирает, а дети без своего эпика ушли бы в «No epic».
	epicOf := map[int64]*store.Task{}
	var need []int64
	for _, t := range tasks {
		if t.Type == "epic" {
			epicOf[t.ID] = t
		}
	}
	for _, t := range tasks {
		if _, seen := epicOf[t.Parent]; t.Type != "epic" && t.Parent != 0 && !seen {
			need = append(need, t.Parent)
			epicOf[t.Parent] = nil
		}
	}
	if len(need) > 0 {
		ps, err := s.List(ctx, store.Filter{IDs: need})
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			if p.Type == "epic" {
				epicOf[p.ID] = p
			}
		}
	}
	// epicGroup — в какой строке «по эпикам» и матрицы стоит задача: ключ строки,
	// эпик (nil — «No epic») и учитывать ли её. «No epic» — задачи без родителя:
	// ссылка `parent IS EMPTY AND type != epic` находит ровно их.
	epicGroup := func(t *store.Task) (string, *store.Task, bool) {
		if t.Type == "epic" {
			return "", nil, false
		}
		if e := epicOf[t.Parent]; e != nil {
			return "e" + strconv.FormatInt(e.ID, 10), e, true
		}
		if t.Parent != 0 {
			return "", nil, false
		}
		return "none", nil, true
	}
	rep.Epics = statusGroups(tasks, func(t *store.Task) (string, string, string, string, bool) {
		key, e, ok := epicGroup(t)
		if !ok {
			return "", "", "", "", false
		}
		if e != nil {
			return key, e.Title, "", statusSearch("parent = " + jql.QuoteJQL(e.Handle()) + scope), true
		}
		return "none", NoEpicName, "", statusSearch("parent IS EMPTY AND type != epic" + scope), true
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
		key, e, ok := epicGroup(t)
		if !ok {
			continue
		}
		name, handle := NoEpicName, ""
		if e != nil {
			name, handle = e.Title, e.Handle()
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
		return EpicLess(a, rowHandle[a], b, rowHandle[b])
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
					base = "parent = " + jql.QuoteJQL(rowHandle[rk])
				}
				cell.Href = statusSearch(base + " AND status = " + jql.QuoteJQL(c.Label) + scope)
			}
			row.Cells = append(row.Cells, cell)
			row.Total += n
		}
		rep.Matrix.Rows = append(rep.Matrix.Rows, row)
	}

	// Списки. Условие каждого — по ключам статусов, и ссылка строится из тех же
	// ключей: число в заголовке совпадает с выдачей поиска.
	roleKeys := workflow.StatusRoles{}
	for _, k := range keys {
		in := infos[k]
		if role := workflow.StatusRole(k, in.Category, in.queue, in.waitsOwner); role != "" {
			roleKeys[role] = append(roleKeys[role], k)
		}
	}
	// Роль задачи — по её собственной категории и флагам статуса из infos.
	taskRole := func(t *store.Task) string {
		in := infos[t.Status]
		// Как на master: «ждёт владельца» — по категории из infos, а не по задаче.
		return workflow.StatusRole(t.Status, t.Category, in.queue, in.waitsOwner && in.Category == "waiting")
	}
	specs := StatusSections
	var shown []*store.Task
	picked := make([][]*store.Task, len(specs))
	for i, sp := range specs {
		for _, t := range tasks {
			if sp.picks(t, taskRole) {
				picked[i] = append(picked[i], t)
			}
		}
		// Дольше всех стоящие — сверху: порядок задаёт давность, её считаем ниже.
		shown = append(shown, picked[i]...)
	}
	at, err := statusSince(ctx, s, shown)
	if err != nil {
		return nil, err
	}
	for i, sp := range specs {
		l := StatusList{Key: sp.key, Title: i18n.Tr(i18n.DefaultLng, "api."+sp.TitleKey), Total: len(picked[i]), Rows: []StatusRow{}}
		for _, t := range picked[i] {
			st := at[t.ID]
			if st == "" {
				st = t.CreatedAt
			}
			h := 0
			if d, err := time.Parse(store.TimeLayout, st); err == nil {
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
		if jql := sp.jql(roleKeys); jql != "" {
			l.Href = statusSearch(jql + scope)
		}
		rep.Lists = append(rep.Lists, l)
	}
	return rep, nil
}

// statusSection — список экрана статуса: ключ, ключ подписи в каталоге, чьи
// задачи в нём (роль статуса; пустая роль — своя проверка) и условие JQL по
// ключам статусов процесса. Ссылка строится из тех же ключей, что и отбор:
// число в заголовке совпадает с выдачей поиска.
type statusSection struct {
	key, TitleKey string `json:"-"`
	role          string // пусто — не роль статуса, а своя проверка задачи (blocked)
	jql           func(roles workflow.StatusRoles) string
}

// StatusSections — порядок и состав списков экрана статуса.
var StatusSections = []statusSection{
	{"owner", "st.list.owner", workflow.RoleWaitsOwner, func(r workflow.StatusRoles) string {
		return roleJQL(r[workflow.RoleWaitsOwner], " AND category = waiting")
	}},
	{"device", "st.list.device", workflow.RoleWaitsDevice, func(r workflow.StatusRoles) string {
		jql := "category = waiting"
		if len(r[workflow.RoleWaitsOwner]) > 0 {
			jql += " AND status NOT IN " + jqlKeyList(r[workflow.RoleWaitsOwner])
		}
		return jql
	}},
	{"review", "st.list.review", workflow.RoleReview, func(r workflow.StatusRoles) string {
		// Ключи в infos уникальны: у роли ревью ровно один статус (или ключ движка).
		return "category = active AND status = " + jql.QuoteJQL(r.Keys(workflow.RoleReview)[0])
	}},
	{"blocked", "st.list.blocked", "",
		func(workflow.StatusRoles) string { return blockedJQL }},
	{"progress", "st.list.progress", workflow.RoleProgress, func(r workflow.StatusRoles) string {
		return roleJQL(r[workflow.RoleProgress], " AND category = active")
	}},
}

// picks — входит ли задача в список.
func (sp statusSection) picks(t *store.Task, roleOf func(*store.Task) string) bool {
	if sp.role == "" {
		return isBlockedOpen(t)
	}
	return roleOf(t) == sp.role
}

// roleJQL — «status IN (...)» по ключам роли; пусто, если у роли нет статусов.
func roleJQL(keys []string, extra string) string {
	if len(keys) == 0 {
		return ""
	}
	return "status IN " + jqlKeyList(keys) + extra
}

// blockedJQL — условие «Blocked» экрана: открытая задача с открытым блокером
// (`is: blocked` сам находит и закрытые, у которых блокер ещё открыт).
const blockedJQL = "is: blocked AND category NOT IN (done, cancelled)"

func isBlockedOpen(t *store.Task) bool {
	return t.Category != "done" && t.Category != "cancelled" && len(t.BlockedByOpen) > 0
}

func jqlKeyList(keys []string) string {
	q := make([]string, len(keys))
	for i, k := range keys {
		q[i] = jql.QuoteJQL(k)
	}
	return "(" + strings.Join(q, ", ") + ")"
}

// EpicLess — эпики по номеру задачи, а не по строке («DOSKA-18» раньше «DOSKA-100»);
// ключ строки группы — «e<id>», «none» (без эпика) идёт в конце.
func EpicLess(ka, ha, kb, hb string) bool {
	ia, ea := strconv.ParseInt(strings.TrimPrefix(ka, "e"), 10, 64)
	ib, eb := strconv.ParseInt(strings.TrimPrefix(kb, "e"), 10, 64)
	if ea == nil && eb == nil && ka != "none" && kb != "none" && ia != ib {
		return ia < ib
	}
	return ha < hb
}

func scopeNoProject(label string) string {
	if label == "" {
		return ""
	}
	return " AND label = " + jql.QuoteJQL(label)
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

// Формы события смены статуса: прежние записи — «Статус: A → B», «Спринт: …, Статус: A → B» и
// «Статус «A» → «B»…» (правка процесса, миграции); новые — ev.chg с полем State (в том числе внутри
// ev.join) и ev.status_remap / ev.status_cat.

// statusSince — когда задачи в последний раз сменили статус: по журналу событий.
func statusSince(ctx context.Context, s *store.Store, ts []*store.Task) (map[int64]string, error) {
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
	// #nosec G202 -- плейсхолдеры по числу id: значения идут аргументами
	rows, err := s.DB.QueryContext(ctx, `SELECT task_id, MAX(at) FROM entries WHERE kind = 'event' AND (text LIKE 'Статус: %' OR text LIKE 'Спринт: %, Статус: %' OR text LIKE 'Статус «%'
		OR key IN ('ev.status_remap', 'ev.status_cat') OR (key IN ('ev.chg', 'ev.join') AND args LIKE '%"v":"State"%'))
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
// (ok=false — задачу не считать).
func statusGroups(tasks []*store.Task, of func(*store.Task) (key, name, color, href string, ok bool), fix func(*StatusGroup)) []StatusGroup {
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
		for _, c := range StatusCatLabels {
			g.Cats = append(g.Cats, StatusCat{Key: c.Key, Label: i18n.Tr(i18n.DefaultLng, "api."+c.I18n), N: counts[key][c.Key]})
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
			return EpicLess(a.Key, a.Handle, b.Key, b.Handle)
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out
}
