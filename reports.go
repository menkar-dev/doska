package main

import (
	"context"
	"database/sql"
	"fmt"
	"html/template"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Отчёты: burndown спринта (sprints.go), velocity по закрытым спринтам,
// cumulative flow по дням и прогресс релизов. Графики — простой SVG без JS;
// всё, что приходит из данных (имена спринтов, версий), экранируется.

// ---------- velocity ----------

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

// Velocity — сделанное и обещанное (SP) по последним n закрытым спринтам
// доски (спринт общий, DOSKA-31). Состав закрытых заморожен (sprint_tasks),
// так что цифры не плывут.
func (s *Store) Velocity(ctx context.Context, n int) (*Velocity, error) {
	if n <= 0 || n > 50 {
		n = 8
	}
	all, err := s.scanSprints(s.db, "s.state = 'closed'")
	if err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].CompletedAt > all[j].CompletedAt })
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

// velocityAvg — среднее «сделано» n последних закрытых спринтов проекта (0 — закрытых нет).
func (s *Store) velocityAvg(q querier, n int) (float64, error) {
	all, err := s.scanSprints(q, "s.state = 'closed'")
	if err != nil {
		return 0, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].CompletedAt > all[j].CompletedAt })
	if len(all) > n {
		all = all[:n]
	}
	if len(all) == 0 {
		return 0, nil
	}
	sum := 0
	for _, sp := range all {
		sum += sp.DonePoints
	}
	return math.Round(float64(sum)/float64(len(all))*10) / 10, nil
}

func shortName(v string, n int) string {
	if utf8.RuneCountInString(v) <= n {
		return v
	}
	return string([]rune(v)[:n-1]) + "…"
}

func esc(v string) string { return template.HTMLEscapeString(v) }

// velocitySVG — график на английском (язык по умолчанию); страницы зовут velocitySVGLang.
func velocitySVG(v *Velocity) template.HTML { return velocitySVGLang(defaultLng, v) }

func velocitySVGLang(lang string, v *Velocity) template.HTML {
	if v == nil || len(v.Sprints) == 0 {
		return template.HTML(`<p class="muted small">` + esc(tr(lang, "vel.empty")) + `</p>`)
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
	fmt.Fprintf(&sb, `<svg class="chart velocity" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, esc(tr(lang, "vel.aria")))
	for _, val := range []int{0, top / 2, top} {
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="grid"/><text x="%.1f" y="%.1f" class="ax" text-anchor="end">%d</text>`,
			l, y(float64(val)), w-r, y(float64(val)), l-4, y(float64(val))+4, val)
	}
	for i, sp := range v.Sprints {
		cx := l + slot*(float64(i)+0.5)
		fmt.Fprintf(&sb, `<g><title>%s</title>`, esc(tr(lang, "vel.title", sp.Name, sp.Committed, sp.Done)))
		fmt.Fprintf(&sb, `<rect class="committed" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx-bw-1, y(float64(sp.Committed)), bw, y(0)-y(float64(sp.Committed)))
		fmt.Fprintf(&sb, `<rect class="done" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx+1, y(float64(sp.Done)), bw, y(0)-y(float64(sp.Done)))
		fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" class="ax" text-anchor="middle">%s</text></g>`, cx, h-14, esc(shortName(sp.Name, 14)))
	}
	if v.Average > 0 {
		fmt.Fprintf(&sb, `<line class="avg" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"><title>%s</title></line>`, l, y(v.Average), w-r, y(v.Average), esc(tr(lang, "vel.avg", fmt.Sprintf("%.1f", v.Average))))
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}

// ---------- cumulative flow ----------

// flowCats — снизу вверх, как принято в CFD: закрытое внизу. queue — не
// категория процесса, а статусы категории active с флагом «очередь» (To Do): взятые, но не начатые задачи идут своей полосой между бэклогом и
// работой, а «в работе» остаётся только то, что правда делают (BOARD-34).
var flowCats = []string{"done", "cancelled", "waiting", "active", "queue", "backlog"}

// queueCat — псевдокатегория очереди в срезах и отчётах.
const queueCat = "queue"

// flowLabel — подпись полосы cumulative flow и доли релиза.
// flowLabelLang — подпись категории потока на языке интерфейса.
func flowLabelLang(lang, c string) string {
	if c == queueCat {
		return tr(lang, "flow.queue")
	}
	return tr(lang, "cat."+c)
}

func flowLabel(c string) string {
	if c == queueCat {
		return "To Do"
	}
	return categoryLabel(c)
}

// flowCatSQL — категория задачи для срезов: очередь отдельно от работы.
const flowCatSQL = `CASE WHEN st.category = 'active' AND st.queue THEN 'queue' ELSE st.category END`

// flowSnapSelect — срез по проектам и категориям на день (параметр — день).
const flowSnapSelect = `SELECT COALESCE(t.project, ''), ?, ` + flowCatSQL + `, COUNT(*), COALESCE(SUM(t.points), 0), false
	FROM tasks t JOIN task_state st ON st.task_id = t.id GROUP BY COALESCE(t.project, ''), ` + flowCatSQL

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

// snapFlow — сегодняшний срез по проектам и категориям; вызывается в write().
func (s *Store) snapFlow(tx *sql.Tx) error {
	day := s.today()
	if _, err := tx.Exec(`DELETE FROM flow_daily WHERE day = ?`, day); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO flow_daily(project, day, category, tasks, points, approx) `+flowSnapSelect, day)
	return err
}

// Flow — cumulative flow за days дней (по умолчанию 30): по каждому дню —
// сколько задач (или SP) в каждой категории. project "" — все проекты, кроме
// архивных.
func (s *Store) Flow(ctx context.Context, project string, days int, unit string) (*Flow, error) {
	if days <= 0 {
		days = 30
	}
	if days > 365 {
		return nil, invalid("за %d дней: не больше 365", days)
	}
	col := "tasks"
	switch unit {
	case "", "tasks":
		unit = "tasks"
	case "points", "sp":
		unit, col = "points", "points"
	default:
		return nil, invalid("единица %q: tasks или points", unit)
	}
	if project != "" {
		if _, err := s.Project(ctx, project); err != nil {
			return nil, err
		}
	}
	now := s.now()
	from := now.AddDate(0, 0, -(days - 1)).Format(dateLayout)
	proj, pargs := "f.project NOT IN (SELECT key FROM projects WHERE archived_at IS NOT NULL)", []any{}
	if project != "" {
		proj, pargs = "f.project = ?", []any{project}
	}
	// День «есть», если в нём записан срез хоть какого-то проекта: срез пишется
	// по всем сразу, и проекта, которого в нём нет, в тот день было ноль. Иначе
	// опустевший проект вечно наследовал бы вчерашние цифры. Дни без срезов
	// (никто ничего не писал) наследуют предыдущий; для начала окна — последний
	// срез до него.
	var seedDay sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(day) FROM flow_daily WHERE day < ?`, from).Scan(&seedDay); err != nil {
		return nil, err
	}
	since := from
	if seedDay.Valid {
		since = seedDay.String
	}
	present := map[string]bool{}
	approx := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT day, MAX(CAST(approx AS integer)) FROM flow_daily WHERE day >= ? GROUP BY day`, since)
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
	rows, err = s.db.QueryContext(ctx, `SELECT f.day, f.category, SUM(f.`+col+`) FROM flow_daily f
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
		d := now.AddDate(0, 0, i-(days-1)).Format(dateLayout)
		if present[d] {
			prev, prevApprox, have = byDay[d], approx[d], true
		}
		if !have {
			continue // данных ещё нет
		}
		cp := map[string]int{}
		for _, c := range flowCats {
			cp[c] = prev[c]
		}
		f.Days = append(f.Days, FlowDay{Day: d, Values: cp, Approx: prevApprox})
	}
	return f, nil
}

func flowSVG(f *Flow) template.HTML { return flowSVGLang(defaultLng, f) }

func flowSVGLang(lang string, f *Flow) template.HTML {
	if f == nil || len(f.Days) == 0 {
		return template.HTML(`<p class="muted small">` + esc(tr(lang, "flow.empty")) + `</p>`)
	}
	const w, h, l, r, t, b = 640.0, 240.0, 40.0, 10.0, 10.0, 28.0
	top := 1
	for _, d := range f.Days {
		sum := 0
		for _, c := range flowCats {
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
	unit := tr(lang, "flow.unit_tasks")
	if f.Unit == "points" {
		unit = "SP"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="chart cfd" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, esc(tr(lang, "flow.aria", unit)))
	// Приблизительные дни (восстановлены по датам создания и закрытия) — фоном.
	lastApprox := -1
	for i, d := range f.Days {
		if d.Approx {
			lastApprox = i
		}
	}
	if lastApprox >= 0 {
		fmt.Fprintf(&sb, `<rect class="approx" x="%.1f" y="%.1f" width="%.1f" height="%.1f"><title>%s</title></rect>`,
			l, t, math.Max(2, x(lastApprox)-l), h-t-b, esc(tr(lang, "flow.approx", f.Days[lastApprox].Day)))
	}
	lower := make([]int, n)
	for _, c := range flowCats {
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
			c, strings.Join(pts, " "), flowLabelLang(lang, c), last, unit, f.Days[n-1].Day)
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

// backfillFlow — срезы за прошлые дни для миграции: по датам создания и
// закрытия. Закрытая к этому дню задача — в своей закрытой категории (или
// «готово», если её с тех пор переоткрыли); открытая — в своей нынешней
// открытой категории, а ныне закрытая до закрытия — «в работе». Помечается
// approx: точной истории категорий до этого дня нет.
func backfillFlow(tx *sql.Tx) error {
	type tk struct {
		project, cat  string
		created, done string
		points        int
	}
	rows, err := tx.Query(`SELECT COALESCE(t.project, ''), st.category, t.created_at, t.done_at, COALESCE(t.points, 0)
		FROM tasks t JOIN task_state st ON st.task_id = t.id`)
	if err != nil {
		return err
	}
	var ts []tk
	first := ""
	localDay := func(stamp string) string {
		at, err := time.Parse(timeLayout, stamp)
		if err != nil {
			if len(stamp) >= 10 {
				return stamp[:10]
			}
			return ""
		}
		return at.Local().Format(dateLayout)
	}
	for rows.Next() {
		var x tk
		var done sql.NullString // NULL — не закрыта (в Postgres done_at бывает только NULL)
		if err := rows.Scan(&x.project, &x.cat, &x.created, &done, &x.points); err != nil {
			rows.Close()
			return err
		}
		x.done = done.String
		x.created = localDay(x.created)
		if x.done != "" {
			x.done = localDay(x.done)
		}
		if x.created != "" && (first == "" || x.created < first) {
			first = x.created
		}
		ts = append(ts, x)
	}
	rows.Close()
	today := time.Now()
	// Сегодня — точный срез: нынешнее состояние известно.
	if _, err := tx.Exec(`INSERT INTO flow_daily(project, day, category, tasks, points, approx)
		SELECT COALESCE(t.project, ''), ?, st.category, COUNT(*), COALESCE(SUM(t.points), 0), false
		FROM tasks t JOIN task_state st ON st.task_id = t.id GROUP BY COALESCE(t.project, ''), st.category`, today.Format(dateLayout)); err != nil {
		return err
	}
	if first == "" {
		return nil
	}
	start, _ := time.ParseInLocation(dateLayout, first, time.Local)
	if lim := today.AddDate(0, 0, -365); start.Before(lim) {
		start = lim
	}
	for d := start; d.Format(dateLayout) < today.Format(dateLayout); d = d.AddDate(0, 0, 1) {
		day := d.Format(dateLayout)
		type key struct{ p, c string }
		agg := map[key][2]int{}
		for _, x := range ts {
			if x.created == "" || x.created > day {
				continue
			}
			c := x.cat
			switch {
			case x.done != "" && x.done <= day:
				if !isClosed(c) {
					c = "done"
				}
			case isClosed(c):
				c = "active"
			}
			v := agg[key{x.project, c}]
			agg[key{x.project, c}] = [2]int{v[0] + 1, v[1] + x.points}
		}
		for k, v := range agg {
			if _, err := tx.Exec(`INSERT INTO flow_daily(project, day, category, tasks, points, approx) VALUES (?,?,?,?,?,true) ON CONFLICT DO NOTHING`,
				k.p, day, k.c, v[0], v[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---------- прогресс релизов ----------

type CatCount struct {
	Category string `json:"category"`
	Label    string `json:"label"`
	Tasks    int    `json:"tasks"`
	Points   int    `json:"points"`
	Pct      int    `json:"pct"` // доля SP (а без оценок — задач) для полосы
}

type ReleaseProgress struct {
	Version *Version   `json:"version"`
	Cats    []CatCount `json:"by_category"`
	Overdue bool       `json:"overdue,omitempty"`
}

// ReleaseReport — релизы проекта (с выпущенными) и разбивка их задач по категориям.
func (s *Store) ReleaseReport(ctx context.Context, project string) ([]ReleaseProgress, error) {
	if project == "" {
		return nil, invalid("прогресс релизов — по проекту: укажите project")
	}
	vs, err := s.Versions(ctx, project, true)
	if err != nil {
		return nil, err
	}
	out := []ReleaseProgress{}
	today := s.today()
	for _, v := range vs {
		rp := ReleaseProgress{Version: v, Overdue: v.Status == "unreleased" && v.ReleaseDate != "" && v.ReleaseDate < today}
		cnt := map[string]*CatCount{}
		rows, err := s.db.QueryContext(ctx, `SELECT `+flowCatSQL+`, COUNT(*), COALESCE(SUM(t.points), 0) FROM tasks t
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

// relBarSVG — полоса релиза: доли категорий слева направо.
func relBarSVG(rp ReleaseProgress) template.HTML { return relBarSVGLang(defaultLng, rp) }

func relBarSVGLang(lang string, rp ReleaseProgress) template.HTML {
	if len(rp.Cats) == 0 {
		return template.HTML(`<span class="muted small">` + esc(tr(lang, "relbar.empty")) + `</span>`)
	}
	var sb strings.Builder
	sb.WriteString(`<svg class="relbar" viewBox="0 0 100 8" preserveAspectRatio="none" role="img" aria-label="` + esc(tr(lang, "relbar.aria")) + `">`)
	x := 0.0
	for _, c := range rp.Cats {
		w := float64(c.Pct)
		if w <= 0 {
			continue
		}
		fmt.Fprintf(&sb, `<rect class="c-%s" x="%.1f" y="0" width="%.1f" height="8"><title>%s</title></rect>`,
			c.Category, x, w, esc(tr(lang, "relbar.title", flowLabelLang(lang, c.Category), c.Tasks, c.Points)))
		x += w
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}
