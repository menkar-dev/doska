package view

import (
	"context"
	"database/sql"
	"fmt"
	"html/template"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Отчёты: burndown, velocity, cumulative flow, прогресс релизов. Графики — SVG без JS; всё из
// данных (имена спринтов, версий) экранируется.

type VelocitySprint struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	CompletedAt string `json:"completed_at"`
	Committed   int    `json:"committed"`
	Done        int    `json:"done"`
	Scope       int    `json:"scope"`
}

type Velocity struct {
	Sprints []VelocitySprint `json:"sprints"` // от старых к новым
	Average float64          `json:"average"` // среднее сделанное за спринт
}

// ClosedSprints — закрытые спринты доски; их отдаёт service.SprintService.
type ClosedSprints interface {
	Closed(ctx context.Context) ([]*service.SprintDTO, error)
}

// Velocity — сделанное и обещанное (SP) по последним n закрытым спринтам доски
// (спринт общий).
func VelocityOf(ctx context.Context, sp ClosedSprints, n int) (*Velocity, error) {
	if n <= 0 || n > 50 {
		n = 8
	}
	all, err := sp.Closed(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].CompletedAt != all[j].CompletedAt {
			return all[i].CompletedAt > all[j].CompletedAt
		}
		return all[i].ID > all[j].ID
	})
	if len(all) > n {
		all = all[:n]
	}
	v := &Velocity{Sprints: []VelocitySprint{}}
	sum := 0
	for i := len(all) - 1; i >= 0; i-- {
		sp := all[i]
		c := 0
		if sp.Committed != nil {
			c = *sp.Committed
		}
		v.Sprints = append(v.Sprints, VelocitySprint{ID: sp.ID, Name: sp.Name, CompletedAt: sp.CompletedAt, Committed: c, Done: sp.DonePoints, Scope: sp.Points})
		sum += sp.DonePoints
	}
	if len(v.Sprints) > 0 {
		v.Average = math.Round(float64(sum)/float64(len(v.Sprints))*10) / 10
	}
	return v, nil
}

func shortName(v string, n int) string {
	if utf8.RuneCountInString(v) <= n {
		return v
	}
	return string([]rune(v)[:n-1]) + "…"
}

// VelocitySVG — график на английском (язык по умолчанию); страницы зовут velocitySVGLang.
func VelocitySVG(v *Velocity) template.HTML { return VelocitySVGLang(i18n.DefaultLng, v) }

func VelocitySVGLang(lang string, v *Velocity) template.HTML {
	if v == nil || len(v.Sprints) == 0 {
		return template.HTML(`<p class="muted small">` + store.Esc(i18n.Tr(lang, "vel.empty")) + `</p>`)
	}
	const w, h, l, r, t, b = 640.0, 220.0, 36.0, 10.0, 10.0, 34.0
	top := 1
	for _, sp := range v.Sprints {
		top = max(top, sp.Committed, sp.Done, sp.Scope)
	}
	y := func(val float64) float64 { return t + (h-t-b)*(1-val/float64(top)) }
	slot := (w - l - r) / float64(len(v.Sprints))
	bw := math.Min(28, slot/3)
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="chart velocity" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, store.Esc(i18n.Tr(lang, "vel.aria")))
	for _, val := range []int{0, top / 2, top} {
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="grid"/><text x="%.1f" y="%.1f" class="ax" text-anchor="end">%d</text>`,
			l, y(float64(val)), w-r, y(float64(val)), l-4, y(float64(val))+4, val)
	}
	for i, sp := range v.Sprints {
		cx := l + slot*(float64(i)+0.5)
		fmt.Fprintf(&sb, `<g><title>%s</title>`, store.Esc(i18n.Tr(lang, "vel.title", sp.Name, sp.Committed, sp.Done)))
		fmt.Fprintf(&sb, `<rect class="committed" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx-bw-1, y(float64(sp.Committed)), bw, y(0)-y(float64(sp.Committed)))
		fmt.Fprintf(&sb, `<rect class="done" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx+1, y(float64(sp.Done)), bw, y(0)-y(float64(sp.Done)))
		fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" class="ax" text-anchor="middle">%s</text></g>`, cx, h-14, store.Esc(shortName(sp.Name, 14)))
	}
	if v.Average > 0 {
		fmt.Fprintf(&sb, `<line class="avg" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"><title>%s</title></line>`, l, y(v.Average), w-r, y(v.Average), store.Esc(i18n.Tr(lang, "vel.avg", fmt.Sprintf("%.1f", v.Average))))
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}

// FlowCats — снизу вверх, как в CFD: закрытое внизу. queue — не категория, а статусы active с
// флагом «очередь»: идут своей полосой между бэклогом и работой.
var FlowCats = []string{"done", "cancelled", "waiting", "active", "queue", "backlog"}

// queueCat — псевдокатегория очереди в срезах и отчётах.
const queueCat = "queue"

// FlowLabelUI — подпись категории потока на странице: имя статуса процесса, у «ждёт» (в процессе
// их несколько) — подпись категории.
func FlowLabelUI(lang string, names i18n.Names, c string) string {
	if v, ok := names[c]; ok {
		return v
	}
	return i18n.Tr(lang, "cat."+c)
}

// flowLabel — подпись категории потока в JSON API (на языке по умолчанию, не зависит от процесса).
func flowLabel(c string) string {
	if c == queueCat {
		return i18n.Tr(i18n.DefaultLng, "api.flow.queue")
	}
	return workflow.CategoryLabel(c)
}

type FlowDay struct {
	Day    string         `json:"day"`
	Values map[string]int `json:"values"` // категория → задач или SP
	Approx bool           `json:"approx,omitempty"`
}

type Flow struct {
	Project string    `json:"project,omitempty"`
	Unit    string    `json:"unit"` // tasks | points
	Days    []FlowDay `json:"days"`
}

// Flow — cumulative flow за days дней (по умолчанию 30): по каждому дню —
// сколько задач (или SP) в каждой категории. project "" — все проекты, кроме
// архивных.
func FlowOf(ctx context.Context, s *store.Store, svc *service.Service, project string, days int, unit string) (*Flow, error) {
	if days <= 0 {
		days = 30
	}
	if days > 365 {
		return nil, i18n.Invalid("err.report.days", days)
	}
	col := "tasks"
	switch unit {
	case "", "tasks":
		unit = "tasks"
	case "points", "sp":
		unit, col = "points", "points"
	default:
		return nil, i18n.Invalid("err.report.unit", unit)
	}
	if project != "" {
		if _, err := svc.Projects().Get(ctx, project); err != nil {
			return nil, err
		}
	}
	now := s.Now()
	from := now.AddDate(0, 0, -(days - 1)).Format(store.DateLayout)
	proj, pargs := "f.project NOT IN (SELECT key FROM projects WHERE archived_at IS NOT NULL)", []any{}
	if project != "" {
		proj, pargs = "f.project = ?", []any{project}
	} else if vis, va := store.VisSQL(ctx, "f.project"); vis != "" {
		proj, pargs = proj+" AND "+vis, va
	}
	// День «есть», если в нём записан срез хоть какого-то проекта: срез пишется по
	// всем сразу, и проекта, которого в нём нет, в тот день было ноль. Иначе
	// опустевший проект вечно наследовал бы вчерашние цифры.
	var seedDay sql.NullString
	if err := s.DB.QueryRowContext(ctx, `SELECT MAX(day) FROM flow_daily WHERE day < ?`, from).Scan(&seedDay); err != nil {
		return nil, err
	}
	since := from
	if seedDay.Valid {
		since = seedDay.String
	}
	present := map[string]bool{}
	approx := map[string]bool{}
	rows, err := s.DB.QueryContext(ctx, `SELECT day, MAX(CAST(approx AS integer)) FROM flow_daily WHERE day >= ? GROUP BY day`, since)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var day string
		var a int
		if err := rows.Scan(&day, &a); err != nil {
			rows.Close()
			return nil, err
		}
		present[day], approx[day] = true, a > 0
	}
	rows.Close()
	// #nosec G202 -- col — одна из констант tasks/points, proj — константа или плейсхолдеры
	rows, err = s.DB.QueryContext(ctx, `SELECT f.day, f.category, SUM(f.`+col+`) FROM flow_daily f
		WHERE f.day >= ? AND `+proj+` GROUP BY f.day, f.category`, append([]any{since}, pargs...)...)
	if err != nil {
		return nil, err
	}
	byDay := map[string]map[string]int{}
	for rows.Next() {
		var day, cat string
		var v int
		if err := rows.Scan(&day, &cat, &v); err != nil {
			rows.Close()
			return nil, err
		}
		if byDay[day] == nil {
			byDay[day] = map[string]int{}
		}
		byDay[day][cat] += v
	}
	rows.Close()
	f := &Flow{Project: project, Unit: unit, Days: []FlowDay{}}
	var prev map[string]int
	prevApprox, have := false, false
	if seedDay.Valid {
		prev, prevApprox, have = byDay[seedDay.String], approx[seedDay.String], true
	}
	for i := 0; i < days; i++ {
		d := now.AddDate(0, 0, i-(days-1)).Format(store.DateLayout)
		if present[d] {
			prev, prevApprox, have = byDay[d], approx[d], true
		}
		if !have {
			continue // данных ещё нет
		}
		cp := map[string]int{}
		for _, c := range FlowCats {
			cp[c] = prev[c]
		}
		f.Days = append(f.Days, FlowDay{Day: d, Values: cp, Approx: prevApprox})
	}
	return f, nil
}

func FlowSVG(f *Flow) template.HTML {
	return FlowSVGLang(i18n.DefaultLng, f, i18n.FallbackNames(i18n.DefaultLng))
}

func FlowSVGLang(lang string, f *Flow, names i18n.Names) template.HTML {
	if f == nil || len(f.Days) == 0 {
		return template.HTML(`<p class="muted small">` + store.Esc(i18n.Tr(lang, "flow.empty")) + `</p>`)
	}
	const w, h, l, r, t, b = 640.0, 240.0, 40.0, 10.0, 10.0, 28.0
	top := 1
	for _, d := range f.Days {
		sum := 0
		for _, c := range FlowCats {
			sum += d.Values[c]
		}
		top = max(top, sum)
	}
	n := len(f.Days)
	x := func(i int) float64 {
		if n == 1 {
			return l + (w-l-r)/2
		}
		return l + float64(i)*(w-l-r)/float64(n-1)
	}
	y := func(v int) float64 { return t + (h-t-b)*(1-float64(v)/float64(top)) }
	unit := i18n.Tr(lang, "flow.unit_tasks")
	if f.Unit == "points" {
		unit = "SP"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="chart cfd" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, store.Esc(i18n.Tr(lang, "flow.aria", unit)))
	// Приблизительные дни (восстановлены по датам создания и закрытия) — фоном.
	lastApprox := -1
	for i, d := range f.Days {
		if d.Approx {
			lastApprox = i
		}
	}
	if lastApprox >= 0 {
		fmt.Fprintf(&sb, `<rect class="approx" x="%.1f" y="%.1f" width="%.1f" height="%.1f"><title>%s</title></rect>`,
			l, t, math.Max(2, x(lastApprox)-l), h-t-b, store.Esc(i18n.Tr(lang, "flow.approx", f.Days[lastApprox].Day)))
	}
	lower := make([]int, n)
	for _, c := range FlowCats {
		upper := make([]int, n)
		for i, d := range f.Days {
			upper[i] = lower[i] + d.Values[c]
		}
		var pts []string
		for i := 0; i < n; i++ {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x(i), y(upper[i])))
		}
		for i := n - 1; i >= 0; i-- {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x(i), y(lower[i])))
		}
		if n == 1 { // один день — полоска
			pts = []string{fmt.Sprintf("%.1f,%.1f", x(0)-4, y(upper[0])), fmt.Sprintf("%.1f,%.1f", x(0)+4, y(upper[0])),
				fmt.Sprintf("%.1f,%.1f", x(0)+4, y(lower[0])), fmt.Sprintf("%.1f,%.1f", x(0)-4, y(lower[0]))}
		}
		last := f.Days[n-1].Values[c]
		fmt.Fprintf(&sb, `<polygon class="c-%s" points="%s"><title>%s: %d %s (%s)</title></polygon>`,
			c, strings.Join(pts, " "), store.Esc(FlowLabelUI(lang, names, c)), last, store.Esc(unit), f.Days[n-1].Day)
		lower = upper
	}
	for _, v := range []int{0, top / 2, top} {
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="grid"/><text x="%.1f" y="%.1f" class="ax" text-anchor="end">%d</text>`,
			l, y(v), w-r, y(v), l-4, y(v)+4, v)
	}
	step := max(1, n/7)
	for i, d := range f.Days {
		if i%step == 0 || i == n-1 {
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" class="ax" text-anchor="middle">%s</text>`, x(i), h-8, d.Day[8:10]+"."+d.Day[5:7])
		}
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}

type CatCount struct {
	Category string `json:"category"`
	Label    string `json:"label"`
	Tasks    int    `json:"tasks"`
	Points   int    `json:"points"`
	Pct      int    `json:"pct"` // доля SP (а без оценок — задач) для полосы
}

type ReleaseProgress struct {
	Version *service.VersionDTO `json:"version"`
	Cats    []CatCount          `json:"by_category"`
	Overdue bool                `json:"overdue,omitempty"`
}

// ReleaseReport — релизы проекта (с выпущенными) и разбивка их задач по категориям.
func ReleaseReport(ctx context.Context, s *store.Store, svc *service.Service, project string) ([]ReleaseProgress, error) {
	if project == "" {
		return nil, i18n.Invalid("err.report.need_project")
	}
	vs, err := svc.Versions().List(ctx, project, true)
	if err != nil {
		return nil, err
	}
	out := []ReleaseProgress{}
	today := s.Today()
	for _, v := range vs {
		rp := ReleaseProgress{Version: v, Overdue: v.Status == "unreleased" && v.ReleaseDate != "" && v.ReleaseDate < today}
		cnt := map[string]*CatCount{}
		rows, err := s.DB.QueryContext(ctx, `SELECT `+store.FlowCatSQL+`, COUNT(*), COALESCE(SUM(t.points), 0) FROM tasks t
			JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = ? GROUP BY 1`, v.ID)
		if err != nil {
			return nil, err
		}
		tasks, points := 0, 0
		for rows.Next() {
			var c CatCount
			if err := rows.Scan(&c.Category, &c.Tasks, &c.Points); err != nil {
				rows.Close()
				return nil, err
			}
			cnt[c.Category] = &c
			tasks += c.Tasks
			points += c.Points
		}
		rows.Close()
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

// RelBarSVG — полоса релиза: доли категорий слева направо.
func RelBarSVG(rp ReleaseProgress) template.HTML {
	return RelBarSVGLang(i18n.DefaultLng, rp, i18n.FallbackNames(i18n.DefaultLng))
}

func RelBarSVGLang(lang string, rp ReleaseProgress, names i18n.Names) template.HTML {
	if len(rp.Cats) == 0 {
		return template.HTML(`<span class="muted small">` + store.Esc(i18n.Tr(lang, "relbar.empty")) + `</span>`)
	}
	var sb strings.Builder
	sb.WriteString(`<svg class="relbar" viewBox="0 0 100 8" preserveAspectRatio="none" role="img" aria-label="` + store.Esc(i18n.Tr(lang, "relbar.aria")) + `">`)
	x := 0.0
	for _, c := range rp.Cats {
		w := float64(c.Pct)
		if w <= 0 {
			continue
		}
		fmt.Fprintf(&sb, `<rect class="c-%s" x="%.1f" y="0" width="%.1f" height="8"><title>%s</title></rect>`,
			c.Category, x, w, store.Esc(i18n.TrnWith(lang, "relbar.title", nil, c.Tasks, FlowLabelUI(lang, names, c.Category), c.Points)))
		x += w
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}

// ReportSprint — спринт отчёта: номер, имя или active (пусто — тоже идущий
// спринт доски).
func ReportSprint(ctx context.Context, sp *service.SprintService, ref string) (*service.SprintDTO, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = "active"
	}
	id, err := sp.ID(ctx, ref)
	if err != nil {
		return nil, err
	}
	return sp.Get(ctx, id)
}
