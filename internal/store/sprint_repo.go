package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Репозиторий спринтов: запросы, сборка модели и записи в таблицы спринтов, их состава и burndown. Решений в нём нет —
// они в internal/issue (sprint_*.go, plan.go). Один на все проекты: planned → active → closed, идущий на всю доску
// один (уникальный индекс); задача — не более чем в одном. Состав — sprint_members: у закрытого замороженный
// (sprint_tasks), у остальных — tasks.sprint.

// sprintRepo — чтения спринтов. Записей у него нет по типу: пишет только sprintTx.
type sprintRepo struct{ q Querier }

// sprintTx — репозиторий над транзакцией единицы работы: чтения видят её записи, записи идут в неё.
type sprintTx struct {
	sprintRepo
	tx    *sql.Tx
	stamp func() string
	today func() string
}

// sprintNameMax — предел имени спринта, как в CHECK таблицы sprints.
const sprintNameMax = issue.SprintNameMax

var (
	_ issue.SprintRepo = sprintRepo{}
	_ issue.SprintTx   = sprintTx{}
)

// SprintRepo — чтения спринтов для сервисного слоя.
func (s *Store) SprintRepo() issue.SprintRepo { return sprintRepo{q: s.DB} }

// SprintUnits — граница транзакции сценариев спринта.
func (s *Store) SprintUnits() issue.SprintUnits { return sprintUnits{s} }

type sprintUnits struct{ s *Store }

func (r sprintUnits) Write(ctx context.Context, fn func(issue.SprintUnit) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(newSprintUnit(r.s, tx)) })
}

// sprintColsFor — колонки спринта и числа по составу; vis сужает состав до видимых принципалу задач.
func sprintColsFor(vis string) string {
	return `s.id, s.name, s.goal, s.state, s.start_date, s.end_date, s.capacity, s.started_at, s.completed_at, s.committed, s.scope_points,
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled'),
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category = 'done'),
	(SELECT COALESCE(SUM(m.points), 0) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled'),
	(SELECT COALESCE(SUM(m.points), 0) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category = 'done'),
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled' AND m.points IS NULL)`
}

// sprintPartial — есть ли в составе задачи вне условия видимости cond; удалённые не в счёт.
func sprintPartial(cond string) string {
	if cond == "" {
		return `, false`
	}
	return `, EXISTS (SELECT 1 FROM sprint_members m JOIN tasks d ON d.id = m.task_id WHERE m.sprint_id = s.id AND m.task_id NOT IN (SELECT t.id FROM tasks t WHERE ` + cond + `))`
}

// Порядок: активный, запланированные по дате начала и заведению, закрытые — свежие сверху.
const sprintOrder = ` ORDER BY CASE s.state WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END,
	CASE WHEN s.state = 'closed' THEN s.completed_at END DESC, s.start_date IS NULL, s.start_date, s.id`

// scanSprints — спринты по условию; числа считаются только по задачам, видимым принципалу контекста.
func scanSprints(ctx context.Context, q Querier, where string, args ...any) ([]*issue.Sprint, error) {
	vis := ""
	cond, vargs := VisSQL(ctx, "t.project")
	if cond != "" {
		vis = " AND m.task_id IN (SELECT t.id FROM tasks t WHERE " + cond + ")"
	}
	var all []any
	for i := 0; i < 6; i++ { // пять чисел и признак частичности
		all = append(all, vargs...)
	}
	rows, err := q.QueryContext(ctx, `SELECT `+sprintColsFor(vis)+sprintPartial(cond)+` FROM sprints s WHERE `+where+sprintOrder, append(all, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*issue.Sprint{}
	for rows.Next() {
		var sp issue.Sprint
		var start, end, at, done sql.NullString
		var capa, comm, scope sql.NullInt64
		if err := rows.Scan(&sp.ID, &sp.Name, &sp.Goal, &sp.State, &start, &end, &capa, &at, &done, &comm, &scope,
			&sp.Tasks, &sp.Done, &sp.Points, &sp.DonePoints, &sp.Unestimated, &sp.Partial); err != nil {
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
		out = append(out, &sp)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	rows.Close()
	apart, err := demoApart(ctx, q)
	for _, sp := range out {
		sp.Demo = apart[sp.ID]
	}
	return out, err
}

// firstSprint — первый спринт выборки; found == false, если она пуста.
func firstSprint(ss []*issue.Sprint, err error) (*issue.Sprint, bool, error) {
	if err != nil || len(ss) == 0 {
		return nil, false, err
	}
	return ss[0], true, nil
}

func (r sprintRepo) Sprint(ctx context.Context, id int64) (*issue.Sprint, bool, error) {
	return firstSprint(scanSprints(ctx, r.q, `s.id = ?`, id))
}

// sprintOrNotFound — спринт для итога пакета правок: нет такого — отказ, как у правил чтения.
func (r sprintRepo) sprintOrNotFound(ctx context.Context, id int64) (*issue.Sprint, error) {
	sp, found, err := r.Sprint(ctx, id)
	if err == nil && !found {
		err = i18n.NotFound("err.nf.sprint_id", id)
	}
	return sp, err
}

func (r sprintRepo) Sprints(ctx context.Context, closed bool) ([]*issue.Sprint, error) {
	if closed {
		return scanSprints(ctx, r.q, `1 = 1`)
	}
	return scanSprints(ctx, r.q, `s.state <> 'closed'`)
}

func (r sprintRepo) ClosedSprints(ctx context.Context) ([]*issue.Sprint, error) {
	return scanSprints(ctx, r.q, `s.state = 'closed'`)
}

func (r sprintRepo) ActiveSprint(ctx context.Context) (*issue.Sprint, bool, error) {
	return firstSprint(scanSprints(ctx, r.q, `s.state = 'active'`))
}

func (r sprintRepo) NextPlanned(ctx context.Context, except int64) (*issue.Sprint, bool, error) {
	// Демо и свои спринты не смешиваются: за спринтом демо идёт спринт демо, за своим — свой.
	apart, err := demoApart(ctx, r.q)
	if err != nil {
		return nil, false, err
	}
	all, err := scanSprints(ctx, r.q, `s.state = 'planned' AND s.id <> ?`, except)
	return firstSprint(slices.DeleteFunc(all, func(sp *issue.Sprint) bool { return sp.Demo != apart[except] }), err)
}

func (r sprintRepo) SprintByName(ctx context.Context, name string) (int64, bool, error) {
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT id FROM sprints WHERE name = ?`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (r sprintRepo) SprintCount(ctx context.Context) (n int, err error) {
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM sprints`).Scan(&n); err != nil {
		return 0, err
	}
	apart, err := demoApart(ctx, r.q)
	return max(n-len(apart), 0), err
}

func (r sprintRepo) SprintNameTaken(ctx context.Context, name string, except int64) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM sprints WHERE name = ? AND id <> ?`, name, except).Scan(&n)
	return n > 0, err
}

func (r sprintRepo) SprintTasks(ctx context.Context, id int64, openOnly bool) ([]issue.Ref, error) {
	if openOnly {
		return refsTx(ctx, r.q, `t.sprint = ? AND st.category NOT IN ('done', 'cancelled')`, id)
	}
	return refsTx(ctx, r.q, `t.sprint = ?`, id)
}

func (r sprintRepo) NextMarked(ctx context.Context, visibleOnly bool) ([]issue.Ref, error) {
	where, args := `t.next_sprint = 1`, []any(nil)
	if vis, va := VisSQL(ctx, "t.project"); visibleOnly && vis != "" {
		where, args = where+" AND "+vis, va
	}
	return refsTx(ctx, r.q, where, args...)
}

// NextPlannedID — номер ближайшего запланированного спринта, тот же, что берёт слово "next".
func NextPlannedID(ctx context.Context, q Querier) (int64, bool, error) {
	id, _, found, err := sprintRefs{q}.NextSprint(ctx)
	return id, found, err
}

func (r sprintRepo) SprintProjects(ctx context.Context, id int64) ([]string, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT DISTINCT COALESCE(project, '') FROM tasks WHERE sprint = ? ORDER BY 1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r sprintRepo) BurndownPoints(ctx context.Context, id int64) ([]issue.BurnPoint, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT day, scope, remaining FROM sprint_burndown WHERE sprint_id = ? ORDER BY day`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.BurnPoint
	for rows.Next() {
		var p issue.BurnPoint
		if err := rows.Scan(&p.Day, &p.Scope, &p.Remaining); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r sprintRepo) BurndownTasks(ctx context.Context, id int64) ([]issue.BurnTask, error) {
	vis, vargs := VisSQL(ctx, "t.project")
	if vis != "" {
		vis = " AND " + vis
	}
	// #nosec G202 -- VisSQL: плейсхолдеры
	rows, err := r.q.QueryContext(ctx, `SELECT COALESCE(m.points, 0), m.category = 'done', COALESCE(t.done_at, '')
		FROM sprint_members m JOIN tasks t ON t.id = m.task_id WHERE m.sprint_id = ? AND m.category <> 'cancelled'`+vis, append([]any{id}, vargs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.BurnTask
	for rows.Next() {
		var t issue.BurnTask
		if err := rows.Scan(&t.Points, &t.Done, &t.DoneAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ClosedMembers — состав закрытых спринтов (sprint 0 — всех) одним запросом. Видны только задачи,
// доступные принципалу; удалённая задача остаётся в составе, но не у ограниченных.
func (r sprintRepo) ClosedMembers(ctx context.Context, sprint int64) (map[int64][]issue.HistMember, error) {
	where, args := ``, []any(nil)
	if sprint != 0 {
		where, args = ` AND m.sprint_id = ?`, []any{sprint}
	}
	// #nosec G202 -- where — константа с плейсхолдером, AndTaskVis вписывает слаги
	rows, err := r.q.QueryContext(ctx, `SELECT m.sprint_id, m.task_id, m.points, m.category FROM sprint_tasks m WHERE 1 = 1`+where+AndTaskVis(ctx), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]issue.HistMember{}
	for rows.Next() {
		var m issue.HistMember
		var pts *int
		if err := rows.Scan(&m.SprintID, &m.TaskID, &pts, &m.Category); err != nil {
			return nil, err
		}
		m.Points = pts
		out[m.SprintID] = append(out[m.SprintID], m)
	}
	return out, rows.Err()
}

func (r sprintRepo) PastSprints(ctx context.Context, task int64) ([]issue.TaskSprint, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT s.id, s.name, s.state, m.points, m.category FROM sprint_tasks m JOIN sprints s ON s.id = m.sprint_id
		WHERE m.task_id = ? ORDER BY s.completed_at, s.id`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.TaskSprint
	for rows.Next() {
		var p issue.TaskSprint
		var m issue.HistMember
		if err := rows.Scan(&p.ID, &p.Name, &p.State, &p.Points, &m.Category); err != nil {
			return nil, err
		}
		p.Outcome = m.Outcome()
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r sprintTx) InsertSprint(ctx context.Context, name string, sp issue.Sprint) (int64, error) {
	return InsertID(ctx, r.tx, `INSERT INTO sprints(name, goal, start_date, end_date, capacity, created_at) VALUES (?,?,?,?,?,?)`,
		name, sp.Goal, nullStr(sp.StartDate), nullStr(sp.EndDate), sp.Capacity, r.stamp())
}

func (r sprintTx) SaveSprint(ctx context.Context, id int64, sp *issue.Sprint) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE sprints SET name = ?, goal = ?, start_date = ?, end_date = ?, capacity = ? WHERE id = ?`,
		sp.Name, sp.Goal, nullStr(sp.StartDate), nullStr(sp.EndDate), sp.Capacity, id)
	return err
}

func (r sprintTx) Activate(ctx context.Context, id int64, sp *issue.Sprint) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE sprints SET state = 'active', started_at = ?, start_date = ?, end_date = ?, goal = ?, capacity = ?, committed = ? WHERE id = ?`,
		r.stamp(), sp.StartDate, sp.EndDate, sp.Goal, sp.Capacity, sp.Points, id)
	return err
}

func (r sprintTx) Freeze(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO sprint_tasks(sprint_id, task_id, points, category)
		SELECT t.sprint, t.id, t.points, st.category FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE t.sprint = ?`, id)
	return err
}

func (r sprintTx) Close(ctx context.Context, id int64, scope int) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE sprints SET state = 'closed', completed_at = ?, scope_points = ? WHERE id = ?`, r.stamp(), scope, id)
	return err
}

func (r sprintTx) Remove(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM sprints WHERE id = ?`, id)
	return err
}

// SnapBurndown пересчитывает сегодняшнюю точку всех активных спринтов.
func (r sprintTx) SnapBurndown(ctx context.Context) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO sprint_burndown(sprint_id, day, scope, remaining)
		SELECT sp.id, ?,
			COALESCE(SUM(CASE WHEN st.category <> 'cancelled' THEN t.points END), 0),
			COALESCE(SUM(CASE WHEN st.category NOT IN ('done', 'cancelled') THEN t.points END), 0)
		FROM sprints sp LEFT JOIN tasks t ON t.sprint = sp.id LEFT JOIN task_state st ON st.task_id = t.id
		WHERE sp.state = 'active' GROUP BY sp.id
		ON CONFLICT(sprint_id, day) DO UPDATE SET scope = excluded.scope, remaining = excluded.remaining`, r.today())
	return err
}

// snapBurndown — точка burndown вне единицы работы спринта: её снимает миграция схемы.
func (s *Store) snapBurndown(ctx context.Context, tx *sql.Tx) error {
	return sprintTx{sprintRepo{q: tx}, tx, s.Stamp, s.Today}.SnapBurndown(ctx)
}

// sprintUnit — единица работы спринта: раздаёт репозиторий спринтов, пишет задачи, события и журнал настроек.
type sprintUnit struct {
	s     *Store
	tx    *sql.Tx
	rules issue.Rules // разбор ссылки на спринт над чтениями этой же транзакции
}

var _ issue.SprintUnit = sprintUnit{}

func newSprintUnit(s *Store, tx *sql.Tx) sprintUnit {
	return sprintUnit{s: s, tx: tx, rules: issue.UnitRules(newTaskUnit(s, tx))}
}

func (u sprintUnit) SprintTx() issue.SprintTx {
	return sprintTx{sprintRepo{q: u.tx}, u.tx, u.s.Stamp, u.s.Today}
}

func (u sprintUnit) Emit(ctx context.Context, e issue.Event) error {
	return u.s.effects(u.tx).Emit(ctx, e)
}

func (u sprintUnit) Author(a string) string { return authorOr(a) }

func (u sprintUnit) Today() string { return u.s.Today() }

func (u sprintUnit) Workflows() issue.WorkflowReader { return workflowRepo{q: u.tx} }

func (u sprintUnit) Tasks() issue.Tx { return issue.NewScope(newTaskUnit(u.s, u.tx)) }

func (u sprintUnit) SetNextSprint(ctx context.Context, task int64, on, touch bool) error {
	return u.tasks().SetNextSprint(ctx, task, on, touch)
}

func (u sprintUnit) ResolveSprint(ctx context.Context, ref string) (*int64, bool, error) {
	return u.rules.ResolveSprint(ctx, ref)
}

func (u sprintUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.auditTx(u.tx).Audit(ctx, author, subject, e)
}

// Записи в задачах при завершении и удалении спринта — taskTx.

func (u sprintUnit) tasks() taskTx { return u.s.taskTx(u.tx, u.tx) }

func (u sprintUnit) ProjectOf(ctx context.Context, task int64) (string, error) {
	return u.tasks().TaskProject(ctx, task)
}

func (u sprintUnit) MoveTask(ctx context.Context, task int64, to *int64) error {
	return u.tasks().MoveTask(ctx, task, to)
}

func (u sprintUnit) SetStatus(ctx context.Context, task int64, status string) error {
	return u.tasks().SetSprintStatus(ctx, task, status)
}

func (u sprintUnit) DetachAll(ctx context.Context, sprint int64) error {
	return u.tasks().DetachAll(ctx, sprint)
}

// Чтения спринтов для записи задачи: ссылка на спринт, имя и объём.

type taskSprints struct {
	sprintRefs
	s *Store
	q Querier
}

func (r taskSprints) SprintName(ctx context.Context, id int64) string {
	var n string
	r.q.QueryRowContext(ctx, `SELECT name FROM sprints WHERE id = ?`, id).Scan(&n)
	return n
}

// SprintLoads — незакрытые спринты: номер → SP и число задач, видимых читающему.
func (r taskSprints) SprintLoads(ctx context.Context) (map[int64]issue.Load, error) {
	vis, args := VisSQL(ctx, "t.project")
	if vis != "" {
		vis = " AND " + vis
	}
	// #nosec G202 -- VisSQL: плейсхолдеры
	rows, err := r.q.QueryContext(ctx, `SELECT t.sprint, COALESCE(SUM(t.points), 0), COUNT(*) FROM tasks t JOIN sprints sp ON sp.id = t.sprint
		WHERE sp.state <> 'closed'`+vis+` GROUP BY t.sprint`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]issue.Load{}
	for rows.Next() {
		var id int64
		var l issue.Load
		if err := rows.Scan(&id, &l.Points, &l.Tasks); err != nil {
			return nil, err
		}
		out[id] = l
	}
	return out, rows.Err()
}

// SprintHead — имя, состояние, ёмкость спринта и velocity.
func (r taskSprints) SprintHead(ctx context.Context, id int64) (issue.SprintHead, error) {
	sp, err := sprintRepo{q: r.q}.sprintOrNotFound(ctx, id)
	if err != nil {
		return issue.SprintHead{}, err
	}
	v, err := r.s.VelocityAvg(ctx, r.q, 3)
	if err != nil {
		return issue.SprintHead{}, err
	}
	return issue.SprintHead{Name: sp.Name, State: sp.State, Capacity: sp.Capacity, Velocity: v}, nil
}

// Разбор ссылки на спринт: правило — issue.ResolveSprint, здесь только строки.
type sprintRefs struct{ q Querier }

func (r sprintRefs) ActiveSprint(ctx context.Context) (int64, string, bool, error) {
	return r.first(ctx, `SELECT id, state FROM sprints WHERE state = 'active'`)
}

func (r sprintRefs) NextSprint(ctx context.Context) (int64, string, bool, error) {
	return r.first(ctx, `SELECT id, state FROM sprints WHERE state = 'planned' ORDER BY start_date IS NULL, start_date, id`)
}

// first — первый спринт выборки мимо демо.
func (r sprintRefs) first(ctx context.Context, query string) (int64, string, bool, error) {
	apart, err := demoApart(ctx, r.q)
	if err != nil {
		return 0, "", false, err
	}
	rows, err := r.q.QueryContext(ctx, query)
	if err != nil {
		return 0, "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var state string
		if err := rows.Scan(&id, &state); err != nil {
			return 0, "", false, err
		}
		if !apart[id] {
			return id, state, true, nil
		}
	}
	return 0, "", false, rows.Err()
}

func (r sprintRefs) SprintByID(ctx context.Context, id int64) (string, bool, error) {
	_, state, found, err := sprintStateRow(r.q.QueryRowContext(ctx, `SELECT id, state FROM sprints WHERE id = ?`, id))
	return state, found, err
}

func (r sprintRefs) SprintByName(ctx context.Context, name string) (int64, string, bool, error) {
	return sprintStateRow(r.q.QueryRowContext(ctx, `SELECT id, state FROM sprints WHERE name = ?`, name))
}

func (r sprintRefs) OpenSprintNames(ctx context.Context) []string {
	names, _ := StringList(ctx, r.q, `SELECT name FROM sprints WHERE state <> 'closed' ORDER BY id`)
	return names
}

func sprintStateRow(r *sql.Row) (id int64, state string, found bool, err error) {
	err = r.Scan(&id, &state)
	return id, state, err == nil, notNoRows(err)
}

// notNoRows — ошибка чтения без «строки нет»: её отсутствие — не отказ.
func notNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
