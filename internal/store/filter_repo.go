package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/sqlq"
)

// filterRepo — чтения сохранённых фильтров: запросы и сборка модели из строк, правил нет. Записей у него нет по
// типу: пишет только filterTx. dialect и now нужны лишь для разбора JQL.
type filterRepo struct {
	q       Querier
	dialect Dialect
	now     func() time.Time
	// scoped — чтения для читающего: фильтр, запрос которого держится за невидимое, ему не показывается, а в
	// запросе остальных остаются только видимые статусы. filterTx читает без отбора (имя уникально на всю доску,
	// правка идёт по хранимому запросу), отобранное там — Visible.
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
	if err := rows.Err(); err != nil || !r.scoped || len(out) == 0 || issue.SeesAll(ctx) {
		return out, err
	}
	rows.Close() // разбор запроса сам читает базу
	return r.visible(ctx, out)
}

// visible — фильтры, запрос которых разбирается под читающим: не называет невидимый проект, статус, задачу. Один
// разбор на фильтр; сломанный для всех фильтр участнику тоже не показывается — найти по нему он ничего не может.
// Чужой фильтр вдобавок не должен нести значения, за которыми может стоять невидимое (showsForeign).
func (r filterRepo) visible(ctx context.Context, fs []*issue.SavedFilter) ([]*issue.SavedFilter, error) {
	sight, err := statusRepo{q: r.q}.sight(ctx)
	if err != nil {
		return nil, err
	}
	me := issue.WriterOf(ctx)
	seen := fs[:0]
	for _, f := range fs {
		jql, facts, err := NarrowJQLStatuses(ctx, r.q, r.dialect, f.JQL, r.now(), sight)
		if err != nil {
			continue
		}
		if own := me != nil && f.Author != "" && (f.Author == me.Author || f.Author == me.Name); !own {
			ok, err := r.showsForeign(ctx, facts)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
		}
		f.JQL = jql
		seen = append(seen, f)
	}
	return seen, nil
}

// showsForeign — все версии и задачи запроса есть среди видимых (несуществующая не отличается от скрытой), а
// свободные значения (text, assignee) идут вместе с явно названным видимым проектом.
func (r filterRepo) showsForeign(ctx context.Context, facts JQLFacts) (bool, error) {
	if facts.Free && !facts.NamesProject {
		return false, nil
	}
	for _, id := range facts.Tasks {
		if !TaskVisible(ctx, r.q, id) {
			return false, nil
		}
	}
	find := func(cond sqlq.Frag, v any) (bool, error) {
		q := sqlq.Cat(sqlq.Const(`SELECT COUNT(*) FROM versions WHERE `), cond, sqlq.Arg(v),
			visPart(ctx, sqlq.Const(` AND `), sqlq.Const(`project`), sqlq.Cat()))
		var n int
		err := r.q.QueryRowContext(ctx, q.SQL(), q.Args()...).Scan(&n)
		return n > 0, err
	}
	for _, name := range facts.Versions {
		if ok, err := find(sqlq.Const(`name = `), name); err != nil || !ok {
			return false, err
		}
	}
	for _, id := range facts.VersionIDs {
		if ok, err := find(sqlq.Const(`id = `), id); err != nil || !ok {
			return false, err
		}
	}
	return true, nil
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
	if r.scoped && !issue.SeesAll(ctx) {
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

func (r filterTx) Visible() issue.FilterRepo {
	v := r.filterRepo
	v.scoped = true
	return v
}

// ShowJQL — для журнала настроек: его читает администратор, поэтому ключи полные, кто бы ни писал.
func (r filterTx) ShowJQL(ctx context.Context, jql string) string {
	return r.filterRepo.ShowJQL(issue.WithPrincipal(issue.WithWriter(ctx, nil), nil), jql)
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
