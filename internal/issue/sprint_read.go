package issue

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения спринтов: нет такого, ссылка, куда класть «одним щелчком», burndown и история закрытого.

// LoadSprint — спринт по номеру; нет такого — NotFound.
func LoadSprint(ctx context.Context, r SprintRepo, id int64) (*Sprint, error) {
	sp, found, err := r.Sprint(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.sprint_id", id)
	}
	return sp, nil
}

// SprintRef — номер спринта по номеру, имени или слову active/current/next (для MCP и отчётов).
func SprintRef(ctx context.Context, r SprintRepo, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if n, err := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); err == nil {
		if _, err := LoadSprint(ctx, r, n); err != nil {
			return 0, err
		}
		return n, nil
	}
	var sp *Sprint
	var id int64
	var found bool
	var err error
	switch {
	case strings.EqualFold(ref, "next"):
		sp, found, err = r.NextPlanned(ctx, 0)
	case strings.EqualFold(ref, "active") || strings.EqualFold(ref, "current"):
		sp, found, err = r.ActiveSprint(ctx)
		found = found && !sp.Demo
	default:
		id, found, err = r.SprintByName(ctx, ref)
	}
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, i18n.NotFound("err.nf.sprint", ref)
	}
	if sp != nil {
		id = sp.ID
	}
	return id, nil
}

// QuickSprint — куда «→ Sprint N» кладёт задачу одним щелчком: идущий спринт, а без него — ближайший
// запланированный. open — открытые спринты в порядке доски; без них — nil.
func QuickSprint(open []*Sprint) *Sprint {
	for _, sp := range open {
		if !sp.Demo {
			return sp
		}
	}
	return nil
}

// BurnPoint — снятая точка burndown: объём и остаток SP на день.
type BurnPoint struct {
	Day              string
	Scope, Remaining int
}

// BurnDay — день спринта: объём и остаток (nil — день ещё не наступил) и идеальная линия.
type BurnDay struct {
	Day       string
	Scope     *int
	Remaining *int
	Ideal     float64
}

// HasBurndown — есть ли у спринта burndown: точки снимаются с запуска.
func HasBurndown(sp *Sprint) bool { return sp.StartDate != "" && sp.State != "planned" }

// SprintBurndown — burndown спринта для читающего. Точки сняты по всей доске, поэтому тому, от кого часть проектов
// скрыта, они не отдаются: дни считаются по видимым задачам.
func SprintBurndown(ctx context.Context, r SprintRepo, id int64, seesAll bool, today string) ([]BurnDay, error) {
	sp, err := LoadSprint(ctx, r, id)
	if err != nil || !HasBurndown(sp) {
		return nil, err
	}
	if seesAll {
		pts, err := r.BurndownPoints(ctx, id)
		if err != nil {
			return nil, err
		}
		return Burndown(sp, pts, today), nil
	}
	ts, err := r.BurndownTasks(ctx, id)
	if err != nil {
		return nil, err
	}
	pts, total := visibleBurn(sp, ts)
	own := *sp
	own.Committed = &total
	return Burndown(&own, pts, today), nil
}

// BurnTask — задача состава для burndown по видимому: DoneAt пуст, если момент закрытия не известен.
type BurnTask struct {
	Points int
	Done   bool
	DoneAt string
}

// visibleBurn — точки по нынешнему составу: объём постоянный, остаток падает в день закрытия задачи.
func visibleBurn(sp *Sprint, ts []BurnTask) ([]BurnPoint, int) {
	day := func(at string) string {
		t, err := time.Parse(TimeLayout, at)
		if err != nil {
			return sp.StartDate
		}
		return max(t.In(time.Local).Format(DateLayout), sp.StartDate)
	}
	total := 0
	burnt := map[string]int{sp.StartDate: 0}
	for _, t := range ts {
		total += t.Points
		if t.Done {
			burnt[day(t.DoneAt)] += t.Points
		}
	}
	days := make([]string, 0, len(burnt))
	for d := range burnt {
		days = append(days, d)
	}
	slices.Sort(days)
	left := total
	pts := make([]BurnPoint, 0, len(days))
	for _, d := range days {
		left -= burnt[d]
		pts = append(pts, BurnPoint{Day: d, Scope: total, Remaining: left})
	}
	return pts, total
}

// Burndown — точки по дням от начала до конца спринта; today — «сегодня» хранилища. Дни без записи
// наследуют предыдущую (ничего не менялось).
func Burndown(sp *Sprint, pts []BurnPoint, today string) []BurnDay {
	end := sp.EndDate
	last := today
	if sp.State == "closed" && sp.CompletedAt != "" {
		if t, err := time.Parse(TimeLayout, sp.CompletedAt); err == nil {
			last = t.In(time.Local).Format(DateLayout)
		}
	}
	if end == "" || last > end {
		end = max(last, sp.StartDate)
	}
	rec := map[string]BurnPoint{}
	for _, p := range pts {
		rec[p.Day] = p
	}
	start, _ := time.Parse(DateLayout, sp.StartDate)
	stop, _ := time.Parse(DateLayout, end)
	n := int(stop.Sub(start).Hours()/24) + 1
	if n > 400 {
		n = 400
	}
	committed := 0
	if sp.Committed != nil {
		committed = *sp.Committed
	}
	out := make([]BurnDay, 0, n)
	var cur *BurnPoint
	for i := 0; i < n; i++ {
		d := start.AddDate(0, 0, i).Format(DateLayout)
		bd := BurnDay{Day: d}
		if n > 1 {
			bd.Ideal = float64(committed) * float64(n-1-i) / float64(n-1)
		}
		if p, ok := rec[d]; ok {
			pp := p
			cur = &pp
		}
		if d <= last && cur != nil {
			sc, rm := cur.Scope, cur.Remaining
			bd.Scope, bd.Remaining = &sc, &rm
		}
		out = append(out, bd)
	}
	return out
}

// HistMember — задача закрытого спринта на момент закрытия.
type HistMember struct {
	SprintID, TaskID int64
	Points           *int
	Category         string
}

func (m HistMember) Done() bool { return m.Category == "done" }

func (m HistMember) Cancelled() bool { return m.Category == "cancelled" }

func (m HistMember) Open() bool { return !m.Done() && !m.Cancelled() }

// ApplyHist пересчитывает сводку спринта по его составу — только видимое принципалу; отменённые не в счёте.
func ApplyHist(sp *Sprint, ms []HistMember) {
	sp.Tasks, sp.Done, sp.Points, sp.DonePoints, sp.Unestimated = 0, 0, 0, 0, 0
	for _, m := range ms {
		if m.Cancelled() {
			continue
		}
		sp.Tasks++
		pts := 0
		if m.Points != nil {
			pts = *m.Points
		} else {
			sp.Unestimated++
		}
		sp.Points += pts
		if m.Done() {
			sp.Done++
			sp.DonePoints += pts
		}
	}
}

// Исход задачи в закрытом спринте.
const (
	SprintDone      = "done"
	SprintCarried   = "carried_over" // не закончена: ушла в другой спринт или в бэклог
	SprintCancelled = "cancelled"
)

// Outcome — исход по категории, замороженной при завершении.
func (m HistMember) Outcome() string {
	switch {
	case m.Done():
		return SprintDone
	case m.Cancelled():
		return SprintCancelled
	}
	return SprintCarried
}

// TaskSprint — спринт в истории задачи; Outcome и Points (SP при завершении) есть только у закрытых.
type TaskSprint struct {
	ID          int64
	Name, State string
	Outcome     string
	Points      *int
}

// SprintPath — спринты задачи по порядку: закрытые, затем нынешний. Сделанная остаётся в закрытом
// спринте и числится нынешней в нём же — второй раз он не добавляется.
func SprintPath(past []TaskSprint, t *Task) []TaskSprint {
	if t.SprintID == nil || slices.ContainsFunc(past, func(p TaskSprint) bool { return p.ID == *t.SprintID }) {
		return past
	}
	return append(slices.Clip(past), TaskSprint{ID: *t.SprintID, Name: t.SprintName, State: t.SprintState})
}
