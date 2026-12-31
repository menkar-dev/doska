package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/menkar-dev/doska/internal/issue"
)

var LinkTypes = issue.LinkTypes

type linkRepo struct {
	q     Querier
	known *fieldCache
}

type linkTx struct {
	linkRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.LinkRepo = linkRepo{}
	_ issue.LinkTx   = linkTx{}
)

func (s *Store) LinkUnits() issue.LinkUnits { return linkUnits{s} }

type linkUnits struct{ s *Store }

func (r linkUnits) Write(ctx context.Context, fn func(issue.LinkScope) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(newLinkUnit(r.s, tx)) })
}

// linkTasks is what a link reads of the tasks.
type linkTasks interface {
	issue.LinkTaskReads
	issue.ValueReads
	Current(ctx context.Context, id int64) (*issue.State, error)
}

type linkUnit struct {
	linkTasks
	issue.LinkTx
	s  *Store
	tx *sql.Tx
}

var _ issue.LinkScope = linkUnit{}

func newLinkUnit(s *Store, tx *sql.Tx) linkUnit {
	t := s.taskTx(tx, tx)
	return linkUnit{t, linkTx{linkRepo{tx, t.known}, tx, s.Stamp}, s, tx}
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

func (t linkTx) InsertImportedLinks(ctx context.Context, links []issue.ImportLink) error {
	at := t.stamp()
	for part := range slices.Chunk(links, batchRows) {
		args := make([]any, 0, len(part)*4)
		for _, l := range part {
			args = append(args, l.Kind, l.Src, l.Dst, at)
		}
		// #nosec G202 -- only placeholders, by the number of rows
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_links(kind, src, dst, created_at) VALUES `+valuesRows(len(part), 4), args...); err != nil {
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
	var key string
	if err := r.q.QueryRowContext(ctx, `SELECT type FROM tasks WHERE id = ?`, id).Scan(&key); err != nil {
		return f, err
	}
	types, err := r.known.dictionary(ctx, r.q)
	if err != nil {
		return f, err
	}
	f.Type, _ = types.Find(key)
	f.Standard = issue.ProjectTypes{}.Filter(types).At(issue.LevelStandard)
	var parent string
	err = r.q.QueryRowContext(ctx, `SELECT p.id, p.type FROM task_links l JOIN tasks p ON p.id = l.src
		WHERE l.kind = 'parent' AND l.dst = ?`, id).Scan(&f.Parent, &parent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return f, err
	}
	f.ParentType, _ = types.Find(parent)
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
		f.Kids++
		if types.Level(ct) == issue.LevelSub {
			f.SubKids = append(f.SubKids, cid)
		}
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
