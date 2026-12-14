package store

import (
	"context"
	"database/sql"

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

func (u taskUnit) Checklists() issue.Lists { return checklistRepo{u.q} }

func (u taskUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.auditTx(u.tx).Audit(ctx, author, subject, e)
}

func (u taskUnit) Emit(ctx context.Context, e issue.Event) error {
	return u.s.effects(u.tx).Emit(ctx, e)
}

func (u taskUnit) Stamp() string { return u.s.Stamp() }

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
