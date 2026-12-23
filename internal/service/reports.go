package service

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Порты чужих доменов, которые нужны отчётам: их исполняют сервисы задач, спринтов, проектов и версий.
type (
	reportTasks interface {
		List(ctx context.Context, f store.Filter) ([]*issue.Task, error)
	}
	reportSprints interface {
		carriedTotals(ctx context.Context) (map[int64]CarriedOverDTO, error)
		Active(ctx context.Context) (*SprintDTO, error)
		Closed(ctx context.Context) ([]*SprintDTO, error)
		ID(ctx context.Context, ref string) (int64, error)
		Get(ctx context.Context, id int64) (*SprintDTO, error)
		Burndown(ctx context.Context, id int64) ([]BurnDayDTO, error)
		CarriedOver(ctx context.Context, sp *SprintDTO) (*CarriedOverDTO, error)
	}
	reportProjects interface {
		Get(ctx context.Context, key string) (*ProjectDTO, error)
		List(ctx context.Context, includeArchived bool) ([]*ProjectDTO, error)
	}
	reportVersions interface {
		List(ctx context.Context, project string, released bool) ([]*VersionDTO, error)
	}
)

// ReportService — экраны и отчёты: дашборд, статус, роадмап, скорость, поток, релизы. Данные — агрегирующие чтения
// ReportRepo и сервисы соседних доменов; видимость проектов — предикат из принципала в запросах и проверка проекта
// ProjectService. Часы передаёт сборка: «сегодня» отчётов — календарный день сервиса.
type ReportService struct {
	repo     issue.ReportRepo
	statuses issue.Statuses
	tasks    reportTasks
	sprints  reportSprints
	projects reportProjects
	versions reportVersions
	now      func() time.Time
	demo     *DemoService // nil — демо на доске не различают
}

func NewReportService(repo issue.ReportRepo, statuses issue.Statuses, tasks reportTasks, sprints reportSprints, projects reportProjects,
	versions reportVersions, now func() time.Time) *ReportService {
	return &ReportService{repo: repo, statuses: statuses, tasks: tasks, sprints: sprints, projects: projects, versions: versions, now: now}
}

func (s *ReportService) today() string { return s.now().Format(store.DateLayout) }

// queueCat — псевдокатегория очереди в срезах и отчётах.
const queueCat = "queue"

// DashCountKeys — порядок счётчиков дашборда.
var DashCountKeys = []struct{ Key, I18n string }{
	{"active", "dash.count.active"},
	{queueCat, "dash.count.queue"},
	{"waiting", "dash.count.waiting"},
	{"backlog", "dash.count.backlog"},
	{"blocked", "dash.count.blocked"}, // не вид, а маркер: считается по открытым блокерам и пересекается с остальными
}

// dashKey — куда задача идёт в счётчиках: очередь отдельно от работы.
func dashKey(t *issue.Task) string {
	if t.Category == "active" && t.Queue {
		return queueCat
	}
	return t.Category
}

func dashCounts(n map[string]int) []DashCountDTO {
	out := make([]DashCountDTO, 0, len(DashCountKeys))
	for _, k := range DashCountKeys {
		out = append(out, DashCountDTO{Key: k.Key, Label: i18n.Tr(i18n.DefaultLng, "api."+k.I18n), N: n[k.Key]})
	}
	return out
}

const dashLimit = 30

// Dashboard — сводка для who ("" — владелец): мои задачи, ждут меня, блокеры, идущие спринты и ближайшие релизы.
// Проекты в архиве не показываются.
func (s *ReportService) Dashboard(ctx context.Context, who string) (*DashboardDTO, error) {
	who = store.NormAssignee(store.WhoFor(ctx, who))
	switch strings.ToLower(who) {
	case "", "mine":
		who = store.Owner()
	case "agents", "none":
		return nil, i18n.Invalid("err.dashboard.assignee", who)
	}
	ctx, demos, err := s.demo.general(ctx, "")
	if err != nil {
		return nil, err
	}
	d := &DashboardDTO{Who: who, Mine: []*issue.Task{}, WaitingOnMe: []WaitingTaskDTO{}, Blockers: []BlockerTaskDTO{}, Sprints: []*SprintDTO{},
		Releases: []*VersionDTO{}, Names: map[string]string{}}
	assignee := who
	if who == store.Owner() {
		assignee = "mine"
	}
	open := []string{"backlog", "active", "waiting"}
	mine, err := s.tasks.List(ctx, store.Filter{Assignee: assignee, Category: open, Sort: "priority"})
	if err != nil {
		return nil, err
	}
	d.MineTotal = len(mine)
	myOpen := map[int64]string{} // моя открытая → её ключ
	mineN := map[string]int{}
	for _, t := range mine {
		myOpen[t.ID] = t.Handle()
		mineN[dashKey(t)]++
		if len(t.OpenBlockers) > 0 {
			mineN["blocked"]++
		}
	}
	d.MineCounts = dashCounts(mineN)
	// Сначала в работе, потом готовые к работе, ждущие и бэклог; внутри — как отсортировал List.
	rank := map[string]int{"active": 0, queueCat: 1, "waiting": 2, "backlog": 3}
	sort.SliceStable(mine, func(i, j int) bool { return rank[dashKey(mine[i])] < rank[dashKey(mine[j])] })

	// Вся доска: открытые задачи неархивных проектов по тем же видам.
	boardN, nBlocked, err := s.repo.OpenCounts(ctx)
	if err != nil {
		return nil, err
	}
	boardN["blocked"] = nBlocked
	d.BoardCounts = dashCounts(boardN)
	if len(mine) > dashLimit {
		mine = mine[:dashLimit]
	}
	d.Mine = mine

	// Ждут меня: владельца — статус с флагом «ждёт владельца» в процессе проекта; любого — открытые задачи,
	// которые держит моя открытая задача.
	blocked, err := s.tasks.List(ctx, store.Filter{Category: open, HasOpenBlockers: true, Sort: "priority"})
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	if who == store.Owner() {
		waiting, err := s.tasks.List(ctx, store.Filter{Category: []string{"waiting"}, Sort: "priority"})
		if err != nil {
			return nil, err
		}
		flagged, err := s.repo.WaitsOwnerTasks(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range waiting {
			if flagged[t.ID] {
				d.WaitingOnMe = append(d.WaitingOnMe, WaitingTaskDTO{Task: t, Reason: t.StatusLabel})
				seen[t.ID] = true
			}
		}
	}
	held := map[int64][]int64{} // блокер → кого держит
	for _, t := range blocked {
		var mineBlocks []string
		for _, b := range t.OpenBlockers {
			held[b] = append(held[b], t.ID)
			if h, ok := myOpen[b]; ok {
				mineBlocks = append(mineBlocks, h)
			}
		}
		if _, me := myOpen[t.ID]; len(mineBlocks) > 0 && !seen[t.ID] && !me {
			d.WaitingOnMe = append(d.WaitingOnMe, WaitingTaskDTO{Task: t, Reason: "waits for " + strings.Join(mineBlocks, ", "), Blocks: mineBlocks})
			seen[t.ID] = true
		}
	}
	d.WaitingTotal = len(d.WaitingOnMe)
	if len(d.WaitingOnMe) > dashLimit {
		d.WaitingOnMe = d.WaitingOnMe[:dashLimit]
	}

	// Блокеры: кто держит больше всех — выше.
	ids := make([]int64, 0, len(held))
	for b := range held {
		ids = append(ids, b)
	}
	sort.Slice(ids, func(i, j int) bool {
		if len(held[ids[i]]) != len(held[ids[j]]) {
			return len(held[ids[i]]) > len(held[ids[j]])
		}
		return ids[i] < ids[j]
	})
	if len(ids) > 0 {
		got, err := s.tasks.List(ctx, store.Filter{IDs: ids})
		if err != nil {
			return nil, err
		}
		byID := map[int64]*issue.Task{}
		for _, t := range got {
			byID[t.ID] = t
		}
		for _, b := range ids {
			t := byID[b]
			if t == nil || t.ProjectArchived {
				continue
			}
			if d.BlockersTotal++; len(d.Blockers) < dashLimit {
				d.Blockers = append(d.Blockers, BlockerTaskDTO{Task: t, Blocked: held[b]})
			}
		}
	}

	// Идущий спринт (он один на доску) и ближайший невыпущенный релиз по каждому проекту.
	if sp, err := s.sprints.Active(ctx); err != nil {
		return nil, err
	} else if sp != nil && !demos.drops(sp.ID) {
		d.Sprints = append(d.Sprints, sp)
	}
	projects, err := s.projects.List(ctx, false)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		if p.Key == issue.HiddenProject(ctx) {
			continue
		}
		d.Names[p.Key] = p.Name
		vs, err := s.versions.List(ctx, p.Key, false)
		if err != nil {
			return nil, err
		}
		var next *VersionDTO
		for _, v := range vs {
			if v.Status != "unreleased" {
				continue
			}
			// С датой — ближайшая; без дат — первая по порядку выпуска.
			if next == nil || (v.ReleaseDate != "" && (next.ReleaseDate == "" || v.ReleaseDate < next.ReleaseDate)) {
				next = v
			}
		}
		if next != nil {
			d.Releases = append(d.Releases, next)
		}
	}
	sort.SliceStable(d.Releases, func(i, j int) bool {
		a, b := d.Releases[i].ReleaseDate, d.Releases[j].ReleaseDate
		return a != "" && (b == "" || a < b)
	})
	return d, nil
}

// Velocity — сделанное и обещанное (SP) по последним n закрытым спринтам доски (спринт общий). project — о каком
// проекте отчёт: от него зависит только, входят ли спринты демо.
func (s *ReportService) Velocity(ctx context.Context, n int, project ...string) (*VelocityDTO, error) {
	if n <= 0 || n > 50 {
		n = 8
	}
	ctx, demos, err := s.demo.general(ctx, strings.Join(project, ""))
	if err != nil {
		return nil, err
	}
	all, err := s.sprints.Closed(ctx)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(sp *SprintDTO) bool { return demos.drops(sp.ID) })
	sort.Slice(all, func(i, j int) bool {
		if all[i].CompletedAt != all[j].CompletedAt {
			return all[i].CompletedAt > all[j].CompletedAt
		}
		return all[i].ID > all[j].ID
	})
	if len(all) > n {
		all = all[:n]
	}
	carried, err := s.sprints.carriedTotals(ctx)
	if err != nil {
		return nil, err
	}
	v := &VelocityDTO{Sprints: []VelocitySprintDTO{}}
	sum := 0
	for i := len(all) - 1; i >= 0; i-- {
		sp := all[i]
		c := 0
		if sp.Committed != nil {
			c = *sp.Committed
		}
		v.Sprints = append(v.Sprints, VelocitySprintDTO{ID: sp.ID, Name: sp.Name, CompletedAt: sp.CompletedAt, Committed: c, Done: sp.DonePoints, Scope: sp.Points, Partial: sp.Partial,
			CarriedOver: carried[sp.ID].Points, CarriedOverTasks: carried[sp.ID].Tasks})
		sum += sp.DonePoints
	}
	if len(v.Sprints) > 0 {
		v.Average = math.Round(float64(sum)/float64(len(v.Sprints))*10) / 10
	}
	return v, nil
}

// FlowCats — снизу вверх, как в CFD: закрытое внизу. queue — не категория, а статусы active с флагом «очередь»:
// идут своей полосой между бэклогом и работой.
var FlowCats = []string{"done", "cancelled", "waiting", "active", "queue", "backlog"}

// flowLabel — подпись категории потока в JSON API (на языке по умолчанию, не зависит от процесса).
func flowLabel(c string) string {
	if c == queueCat {
		return i18n.Tr(i18n.DefaultLng, "api.flow.queue")
	}
	return workflow.CategoryLabel(c)
}

// Flow — cumulative flow за days дней (по умолчанию 30): по каждому дню — сколько задач (или SP) в каждой
// категории. project "" — все проекты, кроме архивных.
func (s *ReportService) Flow(ctx context.Context, project string, days int, unit string) (*FlowDTO, error) {
	if days <= 0 {
		days = 30
	}
	if days > 365 {
		return nil, i18n.Invalid("err.report.days", days)
	}
	points := false
	switch unit {
	case "", "tasks":
		unit = "tasks"
	case "points", "sp":
		unit, points = "points", true
	default:
		return nil, i18n.Invalid("err.report.unit", unit)
	}
	if project != "" {
		if _, err := s.projects.Get(ctx, project); err != nil {
			return nil, err
		}
	}
	ctx, _, err := s.demo.general(ctx, project)
	if err != nil {
		return nil, err
	}
	now := s.now()
	from := now.AddDate(0, 0, -(days - 1)).Format(store.DateLayout)
	// День «есть», если в нём записан срез хоть какого-то проекта: срез пишется по всем сразу, и проекта, которого
	// в нём нет, в тот день было ноль. Иначе опустевший проект вечно наследовал бы вчерашние цифры.
	seedDay, seeded, err := s.repo.FlowSeedDay(ctx, from)
	if err != nil {
		return nil, err
	}
	since := from
	if seeded {
		since = seedDay
	}
	approx, err := s.repo.FlowDays(ctx, since)
	if err != nil {
		return nil, err
	}
	byDay, err := s.repo.FlowSums(ctx, since, project, points)
	if err != nil {
		return nil, err
	}
	f := &FlowDTO{Project: project, Unit: unit, Days: []FlowDayDTO{}}
	var prev map[string]int
	prevApprox, have := false, false
	if seeded {
		prev, prevApprox, have = byDay[seedDay], approx[seedDay], true
	}
	for i := 0; i < days; i++ {
		d := now.AddDate(0, 0, i-(days-1)).Format(store.DateLayout)
		if a, present := approx[d]; present {
			prev, prevApprox, have = byDay[d], a, true
		}
		if !have {
			continue // данных ещё нет
		}
		cp := map[string]int{}
		for _, c := range FlowCats {
			cp[c] = prev[c]
		}
		f.Days = append(f.Days, FlowDayDTO{Day: d, Values: cp, Approx: prevApprox})
	}
	return f, nil
}

// Releases — релизы проекта (с выпущенными) и разбивка их задач по категориям.
func (s *ReportService) Releases(ctx context.Context, project string) ([]ReleaseProgressDTO, error) {
	if project == "" {
		return nil, i18n.Invalid("err.report.need_project")
	}
	vs, err := s.versions.List(ctx, project, true)
	if err != nil {
		return nil, err
	}
	out := []ReleaseProgressDTO{}
	today := s.today()
	for _, v := range vs {
		rp := ReleaseProgressDTO{Version: v, Overdue: v.Status == "unreleased" && v.ReleaseDate != "" && v.ReleaseDate < today}
		totals, err := s.repo.VersionCategories(ctx, v.ID)
		if err != nil {
			return nil, err
		}
		cnt := map[string]*CatCountDTO{}
		tasks, points := 0, 0
		for _, t := range totals {
			cnt[t.Category] = &CatCountDTO{Category: t.Category, Tasks: t.Tasks, Points: t.Points}
			tasks += t.Tasks
			points += t.Points
		}
		for _, c := range []string{"done", "active", "queue", "waiting", "backlog", "cancelled"} {
			x := cnt[c]
			if x == nil {
				continue
			}
			x.Label = flowLabel(c)
			switch {
			case points > 0:
				x.Pct = x.Points * 100 / points
			case tasks > 0:
				x.Pct = x.Tasks * 100 / tasks
			}
			rp.Cats = append(rp.Cats, *x)
		}
		out = append(out, rp)
	}
	return out, nil
}

// Sprint — спринт отчёта: номер, имя или active (пусто — тоже идущий спринт доски).
func (s *ReportService) Sprint(ctx context.Context, ref string) (*SprintDTO, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = "active"
	}
	id, err := s.sprints.ID(ctx, ref)
	if err != nil {
		return nil, err
	}
	return s.sprints.Get(ctx, id)
}

// Burndown — отчёт по спринту: точки по дням и перенесённое.
func (s *ReportService) Burndown(ctx context.Context, ref string) (*BurndownReportDTO, error) {
	sp, err := s.Sprint(ctx, ref)
	if err != nil {
		return nil, err
	}
	days, err := s.sprints.Burndown(ctx, sp.ID)
	if err != nil {
		return nil, err
	}
	carried, err := s.sprints.CarriedOver(ctx, sp)
	if err != nil {
		return nil, err
	}
	return &BurndownReportDTO{Burndown: days, CarriedOver: carried, Sprint: sp}, nil
}

func (s *Service) Reports() *ReportService { return s.reports }
