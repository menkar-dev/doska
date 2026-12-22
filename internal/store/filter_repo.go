package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// filterRepo — чтения сохранённых фильтров: запросы и сборка модели из строк, правил нет. Записей у него нет по
// типу: пишет только filterTx. dialect и now нужны лишь для разбора JQL.
type filterRepo struct {
	q       Querier
	dialect Dialect
	now     func() time.Time
	// scoped — чтения для читающего: фильтр, запрос которого держится за невидимое, ему не показывается.
	// В транзакции записи (filterTx) не ставится: проверки имени видят все фильтры.
	scoped bool
}

// filterTx — репозиторий над транзакцией единицы работы: чтения видят её записи, записи идут в неё.
type filterTx struct {
	filterRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.FilterRepo = filterRepo{}
	_ issue.FilterTx   = filterTx{}
)

// FilterRepo — чтения фильтров для сервисного слоя.
func (s *Store) FilterRepo() issue.FilterRepo {
	return filterRepo{q: s.DB, dialect: s.Dialect, now: func() time.Time { return s.Now() }, scoped: true}
}

func (r filterRepo) scanFilters(ctx context.Context, where string, args ...any) ([]*issue.SavedFilter, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT id, name, jql, author, created_at, updated_at FROM saved_filters WHERE `+where+` ORDER BY name_key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*issue.SavedFilter{}
	for rows.Next() {
		var f issue.SavedFilter
		if err := rows.Scan(&f.ID, &f.Name, &f.JQL, &f.Author, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &f)
	}
	if err := rows.Err(); err != nil || !r.scoped {
		return out, err
	}
	rows.Close() // разбор запроса сам читает базу
	seen := out[:0]
	for _, f := range out {
		if !r.hidden(ctx, f.JQL) {
			seen = append(seen, f)
		}
	}
	return seen, nil
}

// hidden — запрос разбирается без принципала, но не под ним: называет невидимый проект, статус, задачу.
// Сломанный для всех фильтр остаётся виден — чинить его не участнику, но и выдать он ничего не может.
func (r filterRepo) hidden(ctx context.Context, jql string) bool {
	if PrincipalOf(ctx) == nil || IsAdmin(ctx) {
		return false
	}
	if _, err := CompileJQL(ctx, r.q, r.dialect, jql, r.now()); err == nil {
		return false
	}
	_, err := CompileJQL(issue.WithPrincipal(ctx, nil), r.q, r.dialect, jql, r.now())
	return err == nil
}

func (r filterRepo) Filters(ctx context.Context) ([]*issue.SavedFilter, error) {
	return r.scanFilters(ctx, "true")
}

func firstFilter(fs []*issue.SavedFilter, err error) (*issue.SavedFilter, bool, error) {
	if err != nil || len(fs) == 0 {
		return nil, false, err
	}
	return fs[0], true, nil
}

func (r filterRepo) Filter(ctx context.Context, id int64) (*issue.SavedFilter, bool, error) {
	return firstFilter(r.scanFilters(ctx, "id = ?", id))
}

func (r filterRepo) FilterByName(ctx context.Context, name string) (*issue.SavedFilter, bool, error) {
	return firstFilter(r.scanFilters(ctx, "name_key = ?", strings.ToLower(name)))
}

func (r filterRepo) FilterNames(ctx context.Context) ([]string, error) {
	if r.scoped && PrincipalOf(ctx) != nil && !IsAdmin(ctx) {
		fs, err := r.Filters(ctx)
		names := make([]string, len(fs))
		for i, f := range fs {
			names[i] = f.Name
		}
		return names, err
	}
	return StringList(ctx, r.q, `SELECT name FROM saved_filters ORDER BY name_key`)
}

func (r filterRepo) StoreJQL(ctx context.Context, jql string) (string, error) {
	return RewriteJQLStatuses(ctx, r.q, r.dialect, jql, r.now(), true)
}

// ShowJQL — запрос с текущими ключами вместо номеров статусов; не разобралось — как лежит.
func (r filterRepo) ShowJQL(ctx context.Context, jql string) string {
	if out, err := RewriteJQLStatuses(ctx, r.q, r.dialect, jql, r.now(), false); err == nil {
		return out
	}
	return jql
}

func (r filterTx) InsertFilter(ctx context.Context, name, jql, author string) (int64, error) {
	return InsertID(ctx, r.tx, `INSERT INTO saved_filters(name, name_key, jql, author, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
		name, strings.ToLower(name), jql, author, r.stamp(), r.stamp())
}

func (r filterTx) SaveFilter(ctx context.Context, id int64, name, jql string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE saved_filters SET name = ?, name_key = ?, jql = ?, updated_at = ? WHERE id = ?`,
		name, strings.ToLower(name), jql, r.stamp(), id)
	return err
}

func (r filterTx) RemoveFilter(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM saved_filters WHERE id = ?`, id)
	return err
}
