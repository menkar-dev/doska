package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// Связи: весь SQL записи таблицы task_links и чтения графа; правила (виды, циклы, один родитель, типы, архив) — в
// internal/issue. Чтения задач для этих правил (проект, категория, блокеры) — в taskTx.

// LinkTypes — что принимают REST и MCP, с подписями для интерфейса.
var LinkTypes = issue.LinkTypes

// linkRepo — чтения связей: запросы и сборка модели. Записей у него нет по типу: пишет только linkTx.
type linkRepo struct{ q Querier }

// linkTx — репозиторий над транзакцией единицы работы: чтения видят её записи, записи идут в неё.
type linkTx struct {
	linkRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.LinkRepo = linkRepo{}
	_ issue.LinkTx   = linkTx{}
)

// LinkUnits — граница транзакции сценариев связей.
func (s *Store) LinkUnits() issue.LinkUnits { return linkUnits{s} }

type linkUnits struct{ s *Store }

func (r linkUnits) Write(ctx context.Context, fn func(issue.LinkScope) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(newLinkUnit(r.s, tx)) })
}

// linkUnit — единица работы связей: репозиторий связей, чтения задач и события журнала через обработчики эффектов.
type linkUnit struct {
	issue.LinkTaskReads
	issue.LinkTx
	s  *Store
	tx *sql.Tx
}

var _ issue.LinkScope = linkUnit{}

func newLinkUnit(s *Store, tx *sql.Tx) linkUnit {
	return linkUnit{s.taskTx(tx, tx), linkTx{linkRepo{tx}, tx, s.Stamp}, s, tx}
}

func (u linkUnit) Emit(ctx context.Context, e issue.Event) error {
	return u.s.effects(u.tx).Emit(ctx, e)
}

func (r linkRepo) LinkExists(ctx context.Context, kind string, src, dst int64) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_links WHERE kind = ? AND src = ? AND dst = ?`, kind, src, dst).Scan(&n)
	return n > 0, err
}

func (r linkRepo) LinkedFrom(ctx context.Context, kind string, src int64) ([]int64, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT dst FROM task_links WHERE kind = ? AND src = ?`, kind, src)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var d int64
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (t linkTx) InsertLink(ctx context.Context, kind string, src, dst int64) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO task_links(kind, src, dst, created_at) VALUES (?,?,?,?)`, kind, src, dst, t.stamp())
	return err
}

func (t linkTx) InsertParents(ctx context.Context, links []issue.ImportLink) error {
	at := t.stamp()
	for part := range slices.Chunk(links, batchRows) {
		args := make([]any, 0, len(part)*3)
		for _, l := range part {
			args = append(args, l.Parent, l.Child, at)
		}
		rows := strings.TrimSuffix(strings.Repeat("('parent', ?, ?, ?),", len(part)), ",")
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_links(kind, src, dst, created_at) VALUES `+rows, args...); err != nil {
			return err
		}
	}
	return nil
}

func (t linkTx) DeleteLink(ctx context.Context, kind string, src, dst int64) (bool, error) {
	res, err := t.tx.ExecContext(ctx, `DELETE FROM task_links WHERE kind = ? AND src = ? AND dst = ?`, kind, src, dst)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (r linkRepo) TypeFacts(ctx context.Context, id int64) (issue.TypeFacts, error) {
	var f issue.TypeFacts
	if err := r.q.QueryRowContext(ctx, `SELECT type FROM tasks WHERE id = ?`, id).Scan(&f.Type); err != nil {
		return f, err
	}
	err := r.q.QueryRowContext(ctx, `SELECT p.id, p.type FROM task_links l JOIN tasks p ON p.id = l.src
		WHERE l.kind = 'parent' AND l.dst = ?`, id).Scan(&f.Parent, &f.ParentType)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return f, err
	}
	f.Kids = map[string][]int64{}
	rows, err := r.q.QueryContext(ctx, `SELECT c.id, c.type FROM task_links l JOIN tasks c ON c.id = l.dst
		WHERE l.kind = 'parent' AND l.src = ? ORDER BY c.id`, id)
	if err != nil {
		return f, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int64
		var ct string
		if err := rows.Scan(&cid, &ct); err != nil {
			return f, err
		}
		f.Kids[ct] = append(f.Kids[ct], cid)
	}
	return f, rows.Err()
}

func openBlockersTx(ctx context.Context, tx *sql.Tx, id int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT l.src FROM task_links l JOIN task_state bs ON bs.task_id = l.src
		WHERE l.kind = '`+linkBlocks+`' AND l.dst = ? AND bs.category NOT IN (`+closedCategoriesSQL+`) ORDER BY l.src`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
