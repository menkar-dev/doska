package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Спринты. Один на все проекты: planned → active → closed, идущий на всю доску один
// (уникальный индекс); задача — не более чем в одном. После каждой записи
// (Store.write) пересчитывается строка burndown за сегодня, поэтому его кормит любой
// путь записи.

// Sprint — спринт доски; тип и правила — в internal/issue.
type Sprint = issue.Sprint

// Состав спринта — sprint_members: у закрытого замороженный (sprint_tasks), у остальных — tasks.sprint.
func sprintColsFor(vis string) string {
	return `s.id, s.name, s.goal, s.state, s.start_date, s.end_date, s.capacity, s.started_at, s.completed_at, s.committed, s.scope_points,
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled'),
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category = 'done'),
	(SELECT COALESCE(SUM(m.points), 0) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled'),
	(SELECT COALESCE(SUM(m.points), 0) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category = 'done'),
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled' AND m.points IS NULL)`
}

// Порядок: активный, запланированные по дате начала и заведению, закрытые — свежие сверху.
const sprintOrder = ` ORDER BY CASE s.state WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END,
	CASE WHEN s.state = 'closed' THEN s.completed_at END DESC, s.start_date IS NULL, s.start_date, s.id`

func (s *Store) scanSprints(q Querier, where string, args ...any) ([]*Sprint, error) {
	return s.ScanSprintsFor(context.Background(), q, where, args...)
}

// ScanSprintsFor — спринты, где числа считаются только по задачам, видимым принципалу контекста.
func (s *Store) ScanSprintsFor(ctx context.Context, q Querier, where string, args ...any) ([]*Sprint, error) {
	vis, vargs := "", []any(nil)
	if cond, a := VisSQL(ctx, "t.project"); cond != "" {
		vis, vargs = " AND m.task_id IN (SELECT t.id FROM tasks t WHERE "+cond+")", a
	}
	var all []any
	for i := 0; i < 5; i++ {
		all = append(all, vargs...)
	}
	rows, err := q.Query(`SELECT `+sprintColsFor(vis)+` FROM sprints s WHERE `+where+sprintOrder, append(all, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Sprint{}
	today := s.Today()
	for rows.Next() {
		var sp Sprint
		var start, end, at, done sql.NullString
		var capa, comm, scope sql.NullInt64
		if err := rows.Scan(&sp.ID, &sp.Name, &sp.Goal, &sp.State, &start, &end, &capa, &at, &done, &comm, &scope,
			&sp.Tasks, &sp.Done, &sp.Points, &sp.DonePoints, &sp.Unestimated); err != nil {
			return nil, err
		}
		if sp.State == "closed" && scope.Valid && vis == "" {
			// Объём закрытого — каким он был при завершении, вместе с уехавшим хвостом.
			sp.Points = int(scope.Int64)
		}
		sp.StartDate, sp.EndDate, sp.StartedAt, sp.CompletedAt = start.String, end.String, at.String, done.String
		if capa.Valid {
			v := int(capa.Int64)
			sp.Capacity = &v
		}
		if comm.Valid && vis == "" { // обещанное и объём при завершении — суммы по всей доске
			v := int(comm.Int64)
			sp.Committed = &v
		}
		if sp.State == "active" && sp.EndDate != "" {
			d := daysBetween(today, sp.EndDate)
			sp.DaysLeft = &d
		}
		out = append(out, &sp)
	}
	return out, rows.Err()
}

func (s *Store) Today() string { return s.Now().Format(DateLayout) }

func daysBetween(a, b string) int {
	ta, _ := time.Parse(DateLayout, a)
	tb, _ := time.Parse(DateLayout, b)
	return int(tb.Sub(ta).Hours() / 24)
}

// Sprints — спринты доски; closed — и закрытые.
func (s *Store) Sprints(ctx context.Context, closed bool) ([]*Sprint, error) {
	where := `1 = 1`
	if !closed {
		where = `s.state <> 'closed'`
	}
	return s.ScanSprintsFor(ctx, s.DB, where)
}

// QuickSprint — куда «→ Sprint N» кладёт задачу одним щелчком: идущий спринт,
// а без него — ближайший запланированный. Без открытых спринтов — nil.
func (s *Store) QuickSprint(ctx context.Context) (*Sprint, error) {
	all, err := s.ScanSprintsFor(ctx, s.DB, `s.state <> 'closed'`)
	if err != nil || len(all) == 0 { // sprintOrder: идущий, затем запланированные по дате начала
		return nil, err
	}
	return all[0], nil
}

func sprintTx(s *Store, q Querier, id int64) (*Sprint, error) {
	return sprintTxFor(context.Background(), s, q, id)
}

func sprintTxFor(ctx context.Context, s *Store, q Querier, id int64) (*Sprint, error) {
	ss, err := s.ScanSprintsFor(ctx, q, `s.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(ss) == 0 {
		return nil, i18n.NotFound("err.nf.sprint_id", id)
	}
	return ss[0], nil
}

func (s *Store) Sprint(ctx context.Context, id int64) (*Sprint, error) {
	return sprintTxFor(ctx, s, s.DB, id)
}

// ActiveSprint — идущий спринт доски или nil.
func (s *Store) ActiveSprint(ctx context.Context) (*Sprint, error) {
	ss, err := s.ScanSprintsFor(ctx, s.DB, `s.state = 'active'`)
	if err != nil || len(ss) == 0 {
		return nil, err
	}
	return ss[0], nil
}

type (
	SprintInput    = issue.SprintInput
	CompleteInput  = issue.CompleteInput
	CompleteResult = issue.CompleteResult
	PlanInput      = issue.PlanInput
	SprintLoad     = issue.SprintLoad
)

// sprintNameMax — предел имени спринта, как в CHECK таблицы sprints.
const sprintNameMax = issue.SprintNameMax

// NextSprintName — первое свободное «Sprint N»; выбор имени — в internal/issue.
func NextSprintName(q interface {
	QueryRow(string, ...any) *sql.Row
}) string {
	return issue.NextSprintName(rowNames{q})
}

type rowNames struct {
	q interface {
		QueryRow(string, ...any) *sql.Row
	}
}

func (r rowNames) SprintCount() (n int, err error) {
	err = r.q.QueryRow(`SELECT COUNT(*) FROM sprints`).Scan(&n)
	return n, err
}

func (r rowNames) SprintNameTaken(name string, except int64) (bool, error) {
	var n int
	err := r.q.QueryRow(`SELECT COUNT(*) FROM sprints WHERE name = ? AND id <> ?`, name, except).Scan(&n)
	return n > 0, err
}

// resolveSprint — спринт по номеру, имени или слову: "current" ("active") — идущий,
// "next" — ближайший запланированный. "", "0", "none", "backlog" — вне спринта.
func resolveSprint(q Querier, ref string) (*int64, error) {
	ref = strings.TrimSpace(ref)
	switch strings.ToLower(ref) {
	case "", "0", "none", "-", "backlog":
		return nil, nil
	}
	var id int64
	var state string
	var err error
	openNames := func() string {
		names, _ := StringList(q, `SELECT name FROM sprints WHERE state <> 'closed' ORDER BY id`)
		return OptStr(strings.Join(names, ", "))
	}
	if strings.EqualFold(ref, "active") || strings.EqualFold(ref, "current") {
		err = q.QueryRow(`SELECT id, state FROM sprints WHERE state = 'active'`).Scan(&id, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, i18n.Invalid("err.sprint.no_active", openNames())
		}
	} else if strings.EqualFold(ref, "next") {
		// Ближайший запланированный: по дате начала, без даты — в конце, затем по номеру.
		err = q.QueryRow(`SELECT id, state FROM sprints WHERE state = 'planned'
			ORDER BY start_date IS NULL, start_date, id LIMIT 1`).Scan(&id, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, i18n.Invalid("err.sprint.no_planned_list", openNames())
		}
	} else if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		err = q.QueryRow(`SELECT id, state FROM sprints WHERE id = ?`, n).Scan(&id, &state)
	} else {
		err = q.QueryRow(`SELECT id, state FROM sprints WHERE name = ?`, ref).Scan(&id, &state)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, i18n.Invalid("err.sprint.not_found_list", ref, openNames())
	}
	if err != nil {
		return nil, err
	}
	if state == "closed" {
		return nil, i18n.Invalid("err.sprint.closed_add", id)
	}
	return &id, nil
}

// SprintRef — номер спринта по номеру, имени или слову active (для MCP).
func (s *Store) SprintRef(ctx context.Context, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if n, err := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); err == nil {
		if _, err := s.Sprint(ctx, n); err != nil {
			return 0, err
		}
		return n, nil
	}
	var id int64
	q := `SELECT id FROM sprints WHERE name = ?`
	args := []any{ref}
	if strings.EqualFold(ref, "active") || strings.EqualFold(ref, "current") {
		q, args = `SELECT id FROM sprints WHERE state = 'active'`, nil
	}
	if strings.EqualFold(ref, "next") {
		q, args = `SELECT id FROM sprints WHERE state = 'planned' ORDER BY start_date IS NULL, start_date, id LIMIT 1`, nil
	}
	err := s.DB.QueryRowContext(ctx, q, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, i18n.NotFound("err.nf.sprint", ref)
	}
	return id, err
}

// detachFromClosedSprint — переоткрытая задача выходит из закрытого спринта:
// его состав заморожен (sprint_tasks), а задача снова планируется.
func (s *Store) detachFromClosedSprint(tx *sql.Tx, id int64, author string, why i18n.M) error {
	var name string
	err := tx.QueryRow(`SELECT sp.name FROM tasks t JOIN sprints sp ON sp.id = t.sprint WHERE t.id = ? AND sp.state = 'closed'`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tasks SET sprint = NULL WHERE id = ?`, id); err != nil {
		return err
	}
	return s.effects(tx).Emit(&issue.EntryAppended{Task: id, Author: author, Event: issue.SprintDetached(name, why)})
}

// SprintTasks — задачи спринта по рангу, вместе с закрытыми.
func (s *Store) SprintTasks(ctx context.Context, id int64) ([]*Task, error) {
	return s.List(ctx, Filter{Sprint: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}

// snapBurndown пересчитывает сегодняшнюю точку всех активных спринтов.
func (s *Store) snapBurndown(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT INTO sprint_burndown(sprint_id, day, scope, remaining)
		SELECT sp.id, ?,
			COALESCE(SUM(CASE WHEN st.category <> 'cancelled' THEN t.points END), 0),
			COALESCE(SUM(CASE WHEN st.category NOT IN ('done', 'cancelled') THEN t.points END), 0)
		FROM sprints sp LEFT JOIN tasks t ON t.sprint = sp.id LEFT JOIN task_state st ON st.task_id = t.id
		WHERE sp.state = 'active' GROUP BY sp.id
		ON CONFLICT(sprint_id, day) DO UPDATE SET scope = excluded.scope, remaining = excluded.remaining`, s.Today())
	return err
}

// BurnDay — день спринта: объём и остаток (nil — день ещё не наступил) и идеальная линия.
type BurnDay struct {
	Day       string  `json:"day"`
	Scope     *int    `json:"scope,omitempty"`
	Remaining *int    `json:"remaining,omitempty"`
	Ideal     float64 `json:"ideal"`
}

// Burndown — точки по дням от начала до конца спринта. Дни без записи
// наследуют предыдущую (ничего не менялось).
func (s *Store) Burndown(ctx context.Context, id int64) ([]BurnDay, error) {
	sp, err := s.Sprint(ctx, id)
	if err != nil {
		return nil, err
	}
	if sp.StartDate == "" || sp.State == "planned" || !IsAdmin(ctx) { // точки сняты по всей доске
		return []BurnDay{}, nil
	}
	end := sp.EndDate
	last := s.Today()
	if sp.State == "closed" && sp.CompletedAt != "" {
		if t, err := time.Parse(TimeLayout, sp.CompletedAt); err == nil {
			last = t.In(time.Local).Format(DateLayout)
		}
	}
	if end == "" || last > end {
		end = max(last, sp.StartDate)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT day, scope, remaining FROM sprint_burndown WHERE sprint_id = ? ORDER BY day`, id)
	if err != nil {
		return nil, err
	}
	type pt struct{ scope, rem int }
	rec := map[string]pt{}
	for rows.Next() {
		var d string
		var p pt
		if err := rows.Scan(&d, &p.scope, &p.rem); err != nil {
			rows.Close()
			return nil, err
		}
		rec[d] = p
	}
	rows.Close()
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
	var cur *pt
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
			sc, rm := cur.scope, cur.rem
			bd.Scope, bd.Remaining = &sc, &rm
		}
		out = append(out, bd)
	}
	return out, nil
}

// burndownSVG рисует burndown простым SVG: идеальная линия пунктиром,
// остаток — ступенькой, объём — тонкой линией сверху. Без JS.
func burndownSVG(days []BurnDay) template.HTML { return BurndownSVGLang(i18n.DefaultLng, days) }

func BurndownSVGLang(lang string, days []BurnDay) template.HTML {
	if len(days) == 0 {
		return template.HTML(`<p class="muted small">` + Esc(i18n.Tr(lang, "burn.empty")) + `</p>`)
	}
	const w, h, l, r, t, b = 640.0, 220.0, 36.0, 10.0, 10.0, 28.0
	top := 1
	for _, d := range days {
		top = max(top, int(d.Ideal+0.5))
		if d.Scope != nil {
			top = max(top, *d.Scope)
		}
	}
	x := func(i int) float64 {
		if len(days) == 1 {
			return l
		}
		return l + float64(i)*(w-l-r)/float64(len(days)-1)
	}
	y := func(v float64) float64 { return t + (h-t-b)*(1-v/float64(top)) }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="burndown" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, Esc(i18n.Tr(lang, "burn.aria")))
	// Оси и сетка: 0, половина, верх.
	for _, v := range []int{0, top / 2, top} {
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="grid"/><text x="%.1f" y="%.1f" class="ax" text-anchor="end">%d</text>`,
			l, y(float64(v)), w-r, y(float64(v)), l-4, y(float64(v))+4, v)
	}
	step := max(1, len(days)/7)
	for i, d := range days {
		if i%step == 0 || i == len(days)-1 {
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" class="ax" text-anchor="middle">%s</text>`, x(i), h-8, d.Day[8:10]+"."+d.Day[5:7])
		}
	}
	fmt.Fprintf(&sb, `<polyline class="ideal" points="%.1f,%.1f %.1f,%.1f"/>`, x(0), y(days[0].Ideal), x(len(days)-1), y(0))
	var scope, rem []string
	for i, d := range days {
		if d.Remaining == nil {
			continue
		}
		if len(rem) > 0 && i > 0 { // ступенька: сперва по горизонтали до дня
			rem = append(rem, fmt.Sprintf("%.1f,%s", x(i), strings.Split(rem[len(rem)-1], ",")[1]))
			scope = append(scope, fmt.Sprintf("%.1f,%s", x(i), strings.Split(scope[len(scope)-1], ",")[1]))
		}
		rem = append(rem, fmt.Sprintf("%.1f,%.1f", x(i), y(float64(*d.Remaining))))
		scope = append(scope, fmt.Sprintf("%.1f,%.1f", x(i), y(float64(*d.Scope))))
	}
	if len(rem) > 0 {
		fmt.Fprintf(&sb, `<polyline class="scope" points="%s"/>`, strings.Join(scope, " "))
		fmt.Fprintf(&sb, `<polyline class="remaining" points="%s"/>`, strings.Join(rem, " "))
		if len(rem) == 1 { // polyline из одной точки ничего не рисует
			xy := strings.Split(rem[0], ",")
			fmt.Fprintf(&sb, `<circle class="remaining-dot" cx="%s" cy="%s" r="4"/>`, xy[0], xy[1])
		}
		last := days[0]
		for _, d := range days {
			if d.Remaining != nil {
				last = d
			}
		}
		fmt.Fprintf(&sb, `<title>%s</title>`, Esc(i18n.Tr(lang, "burn.title", *last.Remaining, *last.Scope)))
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}

// PlanResult — итог: спринт до правки, объём после, velocity, затронутые задачи.
type PlanResult struct {
	Sprint   *Sprint        `json:"sprint"`
	Velocity float64        `json:"velocity"`
	After    SprintLoad     `json:"after"`
	DryRun   bool           `json:"dry_run,omitempty"`
	Count    int            `json:"count"`
	Tasks    []*Task        `json:"tasks"`
	Failures []BulkFailure  `json:"failures"`
	Warnings []TaskWarnings `json:"warnings,omitempty"`
}
