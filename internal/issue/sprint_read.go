package issue

import (
	"context"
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
	if len(open) == 0 {
		return nil
	}
	return open[0]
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

// HasBurndown — есть ли у спринта burndown: точки снимаются с запуска, по всей доске.
func HasBurndown(sp *Sprint, admin bool) bool {
	return sp.StartDate != "" && sp.State != "planned" && admin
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
