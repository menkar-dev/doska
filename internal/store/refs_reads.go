package store

import (
	"context"
	"database/sql"
	"errors"
	"github.com/menkar-dev/doska/internal/issue"
)

// Чтения разбора ссылок: правила — в issue.ResolveRef и issue.ResolveSprint, здесь только строки.

func (u adminUnit) TaskBySeq(ctx context.Context, prefix string, seq int64) (int64, bool, error) {
	var id int64
	err := u.q.QueryRowContext(ctx, `SELECT t.id FROM tasks t JOIN projects p ON p.key = t.project
		WHERE p.prefix = ? AND t.seq = ?`, prefix, seq).Scan(&id)
	return id, err == nil, notNoRows(err)
}

func (u adminUnit) TaskByOldKey(ctx context.Context, key string) (int64, bool, error) {
	var id int64
	err := u.q.QueryRowContext(ctx, `SELECT task_id FROM task_keys WHERE key = ?`, key).Scan(&id)
	return id, err == nil, notNoRows(err)
}

func (u adminUnit) ActiveSprint(ctx context.Context) (int64, string, bool, error) {
	return sprintStateRow(u.q.QueryRowContext(ctx, `SELECT id, state FROM sprints WHERE state = 'active'`))
}

func (u adminUnit) NextSprint(ctx context.Context) (int64, string, bool, error) {
	return sprintStateRow(u.q.QueryRowContext(ctx, `SELECT id, state FROM sprints WHERE state = 'planned'
		ORDER BY start_date IS NULL, start_date, id LIMIT 1`))
}

func (u adminUnit) SprintByID(ctx context.Context, id int64) (string, bool, error) {
	_, state, found, err := sprintStateRow(u.q.QueryRowContext(ctx, `SELECT id, state FROM sprints WHERE id = ?`, id))
	return state, found, err
}

func (u adminUnit) SprintByName(ctx context.Context, name string) (int64, string, bool, error) {
	return sprintStateRow(u.q.QueryRowContext(ctx, `SELECT id, state FROM sprints WHERE name = ?`, name))
}

func (u adminUnit) OpenSprintNames(ctx context.Context) []string {
	names, _ := StringList(ctx, u.q, `SELECT name FROM sprints WHERE state <> 'closed' ORDER BY id`)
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

// refReads — чтения разбора ссылки над любым запросчиком: для кода вне единицы работы.
func refReads(q Querier) issue.RefReads { return adminUnit{q: q} }
