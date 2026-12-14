package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// TaskUnits — граница транзакции записи задач: единица работы раздаёт репозитории доменов над одной tx.
func (s *Store) TaskUnits() issue.TaskUnits { return taskUnits{s} }

type taskUnits struct{ s *Store }

func (r taskUnits) Write(ctx context.Context, fn func(issue.TaskUnit) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(newTaskUnit(r.s, tx)) })
}

// taskUnit — единица работы записи задач. q — запросчик чтений: транзакция, а вне единицы (tx пуст) — база.
type taskUnit struct {
	s  *Store
	q  Querier
	tx *sql.Tx
}

var _ issue.TaskUnit = taskUnit{}

func newTaskUnit(s *Store, tx *sql.Tx) taskUnit {
	if tx == nil {
		return taskUnit{s: s, q: s.DB}
	}
	return taskUnit{s: s, q: tx, tx: tx}
}

func (u taskUnit) Tasks() issue.TaskTx { return u.s.taskTx(u.q, u.tx) }

func (u taskUnit) Workflows() issue.WorkflowReader { return workflowRepo{q: u.q} }

func (u taskUnit) Projects() issue.ProjectNumbers {
	return projectTx{projectRepo{q: u.q, d: u.s.Dialect}, u.tx, u.s.Stamp}
}

func (u taskUnit) Versions() issue.VersionNames { return versionRepo{q: u.q} }

func (u taskUnit) Sprints() issue.TaskSprints { return taskSprints{sprintRefs{u.q}, u.s, u.q} }

func (u taskUnit) Labels() issue.LabelTx { return labelTx{labelRepo{u.q}, u.tx, u.s.Stamp} }

func (u taskUnit) Links() issue.LinkTx { return linkTx{linkRepo{u.q}, u.tx, u.s.Stamp} }

func (u taskUnit) Checklists() issue.Lists { return issueTx{s: u.s, tx: u.tx, q: u.q} }

func (u taskUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.auditTx(u.tx).Audit(ctx, author, subject, e)
}

func (u taskUnit) Emit(ctx context.Context, e issue.Event) error {
	return u.s.effects(u.tx).Emit(ctx, e)
}

func (u taskUnit) Stamp() string { return u.s.Stamp() }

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

// SprintLoads — незакрытые спринты: номер → SP и число задач.
func (r taskSprints) SprintLoads(ctx context.Context) (map[int64]issue.Load, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT t.sprint, COALESCE(SUM(t.points), 0), COUNT(*) FROM tasks t JOIN sprints sp ON sp.id = t.sprint
		WHERE sp.state <> 'closed' GROUP BY t.sprint`)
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
	return sprintStateRow(r.q.QueryRowContext(ctx, `SELECT id, state FROM sprints WHERE state = 'active'`))
}

func (r sprintRefs) NextSprint(ctx context.Context) (int64, string, bool, error) {
	return sprintStateRow(r.q.QueryRowContext(ctx, `SELECT id, state FROM sprints WHERE state = 'planned'
		ORDER BY start_date IS NULL, start_date, id LIMIT 1`))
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

// Разбор ссылки на задачу: правило — issue.ResolveRef, здесь только строки.

func (r taskRepo) TaskBySeq(ctx context.Context, prefix string, seq int64) (int64, bool, error) {
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT t.id FROM tasks t JOIN projects p ON p.key = t.project
		WHERE p.prefix = ? AND t.seq = ?`, prefix, seq).Scan(&id)
	return id, err == nil, notNoRows(err)
}

func (r taskRepo) TaskByOldKey(ctx context.Context, key string) (int64, bool, error) {
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT task_id FROM task_keys WHERE key = ?`, key).Scan(&id)
	return id, err == nil, notNoRows(err)
}

// refReads — чтения разбора ссылки над любым запросчиком: для кода вне единицы работы.
func refReads(q Querier) issue.RefReads { return taskRepo{q: q} }

// VersionName — имя версии для журнала задачи; «—», если версии не прочитать.
func (r versionRepo) VersionName(ctx context.Context, id int64) string { return r.versionName(ctx, id) }

// Чтения планирования вне единицы работы.

// PlanReads — номер задачи из запроса и velocity для итога планирования.
func (s *Store) PlanReads() issue.PlanReads { return planReads{s} }

type planReads struct{ s *Store }

func (r planReads) TaskRef(ctx context.Context, ref string) (int64, error) {
	return ResolveRef(ctx, r.s.DB, ref)
}

func (r planReads) Velocity(ctx context.Context) (float64, error) {
	return r.s.VelocityAvg(ctx, r.s.DB, 3)
}
