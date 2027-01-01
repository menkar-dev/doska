package service

import (
	"context"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// "Blocked" is a marker by open blockers, so it overlaps the other counters.

const (
	statusListMax = 30
	statusDays    = 7 // window of "done in"
)

// English; the page translates them by language through grpName
const (
	NoProjectName = "No project"
	NoEpicName    = "No epic"
)

var statusCatRank = map[string]int{"active": 0, "waiting": 1, queueCat: 2, "backlog": 3, "done": 4, "cancelled": 5}

var StatusCatLabels = []struct{ Key, I18n string }{
	{"active", "st.cat.active"}, {queueCat, "st.cat.queue"}, {"waiting", "st.cat.waiting"},
	{"backlog", "st.cat.backlog"}, {"done", "st.cat.done"}, {"cancelled", "st.cat.cancelled"},
}

func statusSearch(jql string) string { return "/search?" + url.Values{"jql": {jql}}.Encode() }

// starts with " AND "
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

type statusInfo struct {
	StatusCounterDTO
	queue, waitsOwner bool
	order             int
}

func (s *ReportService) Status(ctx context.Context, project, label string) (*StatusReportDTO, error) {
	project, label = strings.TrimSpace(project), strings.TrimPrefix(strings.TrimSpace(label), "#")
	ctx, _, err := s.demo.general(ctx, project)
	if err != nil {
		return nil, err
	}
	tasks, err := s.tasks.List(ctx, store.Filter{Project: project, Tag: label, IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	now := s.now()
	rep := &StatusReportDTO{Project: project, Label: label, Total: len(tasks), At: now.UTC().Format(store.TimeLayout),
		Counters: []StatusCounterDTO{}, Projects: []StatusGroupDTO{}, Epics: []StatusGroupDTO{}, Lists: []StatusListDTO{}}
	scope := statusScope(project, label)

	infos := map[string]*statusInfo{}
	var keys []string
	add := func(in statusInfo) {
		cat := in.Category
		if cat == "active" && in.queue {
			cat = queueCat
		}
		in.order = statusCatRank[cat]*1000 + len(keys)
		if in.Category == "done" {
			z := 0
			in.N7, in.SP7 = &z, jql.PtrCount(0)
		}
		infos[in.Key] = &in
		keys = append(keys, in.Key)
	}
	// A key shared by two processes merges into the first entry.
	defs, err := s.processStatuses(ctx, project)
	if err != nil {
		return nil, err
	}
	for _, d := range defs {
		if o, ok := infos[d.Key]; ok {
			o.waitsOwner = o.waitsOwner || d.WaitsOwner
			continue
		}
		add(statusInfo{StatusCounterDTO: StatusCounterDTO{Key: d.Key, Label: d.Label, Color: d.Color, Category: d.Category},
			queue: d.Queue, waitsOwner: d.WaitsOwner})
	}
	// An issue whose status is in none of the processes (archived project without ?project=) is still counted.
	for _, t := range tasks {
		if infos[t.Status] != nil {
			continue
		}
		// not stored on the issue
		waits, err := s.statusWaitsOwner(ctx, t.Status, t.Project)
		if err != nil {
			return nil, err
		}
		in := statusInfo{queue: t.Queue, waitsOwner: waits}
		in.Key, in.Label, in.Category, in.Color = t.Status, t.StatusLabel, t.Category, t.StatusColor
		if in.Label == "" {
			in.Label = t.Status
		}
		add(in)
	}
	sort.SliceStable(keys, func(i, j int) bool { return infos[keys[i]].order < infos[keys[j]].order })

	since := now.AddDate(0, 0, -statusDays)
	blocked := StatusCounterDTO{Key: "blocked", Label: i18n.Tr(i18n.DefaultLng, "st.cat.blocked"), Marker: true, Href: statusSearch(blockedJQL + scope)}
	pts := func(t *issue.Task) int {
		if t.Points != nil {
			return *t.Points
		}
		return 0
	}
	// Statuses with one label read as one: the number and the link cover all their keys.
	feeds := map[string][]string{}
	labels, err := s.statuses.All(ctx)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		low := strings.ToLower(infos[k].Label)
		set := []string{k}
		for _, l := range labels {
			if strings.ToLower(l.Label) == low && !slices.Contains(set, l.Key) {
				set = append(set, l.Key)
			}
		}
		infos[k].Href = statusSearch(statusIs(set) + scope)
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
	// Work is stopped there too.
	lastWait := -1
	for i, k := range keys {
		if infos[k].Category == "waiting" {
			lastWait = i
		}
	}
	for i, k := range keys {
		rep.Counters = append(rep.Counters, infos[k].StatusCounterDTO)
		if i == lastWait {
			rep.Counters = append(rep.Counters, blocked)
		}
	}
	if lastWait < 0 {
		rep.Counters = append(rep.Counters, blocked)
	}

	rep.Projects = statusGroups(tasks, func(t *issue.Task) (string, string, string, string, bool) {
		if t.Project == "" {
			return "", NoProjectName, "", "", true
		}
		return t.Project, t.ProjectName, t.ProjectColor, statusSearch("project = " + jql.QuoteJQL(t.Project) + scopeNoProject(label)), true
	}, nil)
	if project != "" {
		rep.Projects = filterGroups(rep.Projects, func(g StatusGroupDTO) bool { return g.Key == project })
	}

	types, err := s.typeDict(ctx)
	if err != nil {
		return nil, err
	}
	top := func(t *issue.Task) bool { return types.Level(t.Type) == issue.LevelTop }
	// Parent epics are loaded apart: the filter drops them and children would fall into "No epic".
	epicOf := map[int64]*issue.Task{}
	var need []int64
	for _, t := range tasks {
		if top(t) {
			epicOf[t.ID] = t
		}
	}
	for _, t := range tasks {
		if _, seen := epicOf[t.Parent]; !top(t) && t.Parent != 0 && !seen {
			need = append(need, t.Parent)
			epicOf[t.Parent] = nil
		}
	}
	if len(need) > 0 {
		ps, err := s.tasks.List(ctx, store.Filter{IDs: need})
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			if top(p) {
				epicOf[p.ID] = p
			}
		}
	}
	// "No epic" is the issues without a parent, exactly what the noTop link finds.
	noTop := noParentBelowTop(types.OfLevel(issue.LevelTop))
	epicGroup := func(t *issue.Task) (string, *issue.Task, bool) {
		if top(t) {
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
	rep.Epics = statusGroups(tasks, func(t *issue.Task) (string, string, string, string, bool) {
		key, e, ok := epicGroup(t)
		if !ok {
			return "", "", "", "", false
		}
		if e != nil {
			return key, e.Title, "", statusSearch("parent = " + jql.QuoteJQL(e.Handle()) + scope), true
		}
		return "none", NoEpicName, "", statusSearch(noTop + scope), true
	}, func(g *StatusGroupDTO) {
		if strings.HasPrefix(g.Key, "e") && g.Key != "none" {
			id, _ := strconv.ParseInt(g.Key[1:], 10, 64)
			if e := epicOf[id]; e != nil {
				g.Handle = e.Handle()
			}
		}
	})

	used := map[string]bool{}
	cells := map[string]map[string]int{} // row to status to count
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
			rep.Matrix.Cols = append(rep.Matrix.Cols, StatusColDTO{Key: k, Label: in.Label, Color: in.Color})
		}
	}
	sort.SliceStable(rowOrder, func(i, j int) bool {
		a, b := rowOrder[i], rowOrder[j]
		if (a == "none") != (b == "none") {
			return b == "none"
		}
		return EpicLess(a, rowHandle[a], b, rowHandle[b])
	})
	rep.Matrix.Rows = []MatrixRowDTO{}
	for _, rk := range rowOrder {
		row := MatrixRowDTO{Handle: rowHandle[rk], Name: rowName[rk], Cells: []MatrixCellDTO{}}
		for _, c := range rep.Matrix.Cols {
			n := cells[rk][c.Key]
			cell := MatrixCellDTO{N: n}
			if n > 0 {
				base := noTop
				if rk != "none" {
					base = "parent = " + jql.QuoteJQL(rowHandle[rk])
				}
				cell.Href = statusSearch(base + " AND " + statusIs([]string{c.Key}) + scope)
			}
			row.Cells = append(row.Cells, cell)
			row.Total += n
		}
		rep.Matrix.Rows = append(rep.Matrix.Rows, row)
	}

	// The link is built from the keys of the selection, so the number in the heading matches the search.
	roleKeys := workflow.StatusRoles{}
	for _, k := range keys {
		in := infos[k]
		if role := workflow.StatusRole(k, in.Category, in.queue, in.waitsOwner); role != "" {
			roleKeys[role] = append(roleKeys[role], k)
		}
	}
	// by the category and flags of the status
	taskRole := func(t *issue.Task) string {
		in := infos[t.Status]
		// waits_owner goes by the category in infos, not by the issue
		return workflow.StatusRole(t.Status, t.Category, in.queue, in.waitsOwner && in.Category == "waiting")
	}
	specs := StatusSections
	var shown []*issue.Task
	picked := make([][]*issue.Task, len(specs))
	for i, sp := range specs {
		for _, t := range tasks {
			if sp.picks(t, taskRole) {
				picked[i] = append(picked[i], t)
			}
		}
		// ordered by age below
		shown = append(shown, picked[i]...)
	}
	at, err := s.statusSince(ctx, shown)
	if err != nil {
		return nil, err
	}
	for i, sp := range specs {
		// not every workflow has a status of this kind; the other lists are always there
		if sp.role == workflow.RoleWaitsDevice && len(roleKeys[sp.role]) == 0 && len(picked[i]) == 0 {
			continue
		}
		l := StatusListDTO{Key: sp.key, Title: i18n.Tr(i18n.DefaultLng, "api."+sp.TitleKey), Total: len(picked[i]), Rows: []StatusRowDTO{}}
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
			l.Rows = append(l.Rows, StatusRowDTO{ID: t.ID, Key: t.Handle(), Title: t.Title, Status: t.StatusLabel, Assignee: t.Assignee,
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

// role says whose issues the list holds; empty means its own check.
type statusSection struct {
	key, TitleKey string `json:"-"`
	role          string // empty: its own check of the issue (blocked)
	jql           func(roles workflow.StatusRoles) string
}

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
		// The review role has exactly one status, or the engine's key.
		return "category = active AND status = " + jql.QuoteJQL(r.Keys(workflow.RoleReview)[0])
	}},
	{"blocked", "st.list.blocked", "",
		func(workflow.StatusRoles) string { return blockedJQL }},
	{"progress", "st.list.progress", workflow.RoleProgress, func(r workflow.StatusRoles) string {
		return roleJQL(r[workflow.RoleProgress], " AND category = active")
	}},
}

func (sp statusSection) picks(t *issue.Task, roleOf func(*issue.Task) string) bool {
	if sp.role == "" {
		return isBlockedOpen(t)
	}
	return roleOf(t) == sp.role
}

func roleJQL(keys []string, extra string) string {
	if len(keys) == 0 {
		return ""
	}
	return "status IN " + jqlKeyList(keys) + extra
}

// `is: blocked` also finds closed issues whose blocker is still open.
const blockedJQL = "is: blocked AND category NOT IN (done, cancelled)"

func isBlockedOpen(t *issue.Task) bool {
	return t.Category != "done" && t.Category != "cancelled" && len(t.BlockedByOpen) > 0
}

func statusIs(keys []string) string {
	if len(keys) == 1 {
		return "status = " + jql.QuoteJQL(keys[0])
	}
	return "status IN " + jqlKeyList(keys)
}

func jqlKeyList(keys []string) string {
	q := make([]string, len(keys))
	for i, k := range keys {
		q[i] = jql.QuoteJQL(k)
	}
	return "(" + strings.Join(q, ", ") + ")"
}

// By issue number, not as a string (TSK-18 before TSK-100); "none" goes last.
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

func filterGroups(gs []StatusGroupDTO, keep func(StatusGroupDTO) bool) []StatusGroupDTO {
	out := gs[:0]
	for _, g := range gs {
		if keep(g) {
			out = append(out, g)
		}
	}
	return out
}

func (s *ReportService) statusSince(ctx context.Context, ts []*issue.Task) (map[int64]string, error) {
	seen := map[int64]bool{}
	var ids []int64
	for _, t := range ts {
		if !seen[t.ID] {
			seen[t.ID] = true
			ids = append(ids, t.ID)
		}
	}
	return s.repo.StatusChangedAt(ctx, ids)
}

// ok=false leaves the issue out.
func statusGroups(tasks []*issue.Task, of func(*issue.Task) (key, name, color, href string, ok bool), fix func(*StatusGroupDTO)) []StatusGroupDTO {
	byKey := map[string]*StatusGroupDTO{}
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
			g = &StatusGroupDTO{Key: key, Name: name, Color: color, Href: href}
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
	out := make([]StatusGroupDTO, 0, len(order))
	for _, key := range order {
		g := byKey[key]
		for _, c := range StatusCatLabels {
			g.Cats = append(g.Cats, StatusCatDTO{Key: c.Key, Label: i18n.Tr(i18n.DefaultLng, "api."+c.I18n), N: counts[key][c.Key]})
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

// An empty project means all that are not archived.
func (s *ReportService) processStatuses(ctx context.Context, project string) ([]issue.Status, error) {
	if project == "" {
		return s.statuses.OfLiveProjects(ctx)
	}
	if !issue.CanSee(ctx, project) {
		return nil, nil // as for a missing project
	}
	return s.statuses.OfProject(ctx, project)
}

func (s *ReportService) statusWaitsOwner(ctx context.Context, key, project string) (bool, error) {
	sts, err := s.statuses.OfProject(ctx, project)
	if err != nil {
		return false, err
	}
	for _, st := range sts {
		if st.Key == key {
			return st.WaitsOwner, nil
		}
	}
	return false, nil
}

func noParentBelowTop(top []string) string {
	q := "parent IS EMPTY"
	quoted := make([]string, len(top))
	for i, k := range top {
		quoted[i] = jql.QuoteJQL(k)
	}
	switch len(top) {
	case 0:
		return q
	case 1:
		return q + " AND type != " + quoted[0]
	}
	return q + " AND type NOT IN (" + strings.Join(quoted, ", ") + ")"
}
