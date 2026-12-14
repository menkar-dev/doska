package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
)

// Связи: чтения и записи строк task_links; правила (виды, циклы, один родитель, типы, архив) — в internal/issue.

// LinkTypes — что принимают REST и MCP, с подписями для интерфейса.
var LinkTypes = issue.LinkTypes

// LinkRepo — порт сценариев связей над единицей работы хранилища.
func (s *Store) LinkRepo() issue.LinkRepo { return linkRepo{s} }

type linkRepo struct{ s *Store }

func (r linkRepo) CheckWrite(ctx context.Context, ids ...int64) error {
	return r.s.writeIDs(ctx, ids...)
}

func (r linkRepo) Write(ctx context.Context, fn func(issue.LinkTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(newIssueTx(r.s, tx)) })
}

func (t issueTx) LinkTarget(ctx context.Context, id int64) (issue.LinkTarget, error) {
	task, err := getTx(ctx, t.tx, id)
	if err != nil {
		return issue.LinkTarget{}, err
	}
	return issue.LinkTarget{Project: task.Project, Archived: task.ProjectArchived}, nil
}

func (t issueTx) LinkExists(ctx context.Context, kind string, src, dst int64) (bool, error) {
	var n int
	err := t.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_links WHERE kind = ? AND src = ? AND dst = ?`, kind, src, dst).Scan(&n)
	return n > 0, err
}

func (t issueTx) LinkedFrom(ctx context.Context, kind string, src int64) ([]int64, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT dst FROM task_links WHERE kind = ? AND src = ?`, kind, src)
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

func (t issueTx) InsertLink(ctx context.Context, kind string, src, dst int64) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO task_links(kind, src, dst, created_at) VALUES (?,?,?,?)`, kind, src, dst, t.s.Stamp())
	return err
}

func (t issueTx) DeleteLink(ctx context.Context, kind string, src, dst int64) (bool, error) {
	res, err := t.tx.ExecContext(ctx, `DELETE FROM task_links WHERE kind = ? AND src = ? AND dst = ?`, kind, src, dst)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (t issueTx) TypeFacts(ctx context.Context, id int64) (issue.TypeFacts, error) {
	var f issue.TypeFacts
	if err := t.tx.QueryRowContext(ctx, `SELECT type FROM tasks WHERE id = ?`, id).Scan(&f.Type); err != nil {
		return f, err
	}
	err := t.tx.QueryRowContext(ctx, `SELECT p.id, p.type FROM task_links l JOIN tasks p ON p.id = l.src
		WHERE l.kind = 'parent' AND l.dst = ?`, id).Scan(&f.Parent, &f.ParentType)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return f, err
	}
	f.Kids = map[string][]int64{}
	rows, err := t.tx.QueryContext(ctx, `SELECT c.id, c.type FROM task_links l JOIN tasks c ON c.id = l.dst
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

func (t issueTx) Category(ctx context.Context, id int64) (string, error) {
	var c string
	err := t.tx.QueryRowContext(ctx, `SELECT category FROM task_state WHERE task_id = ?`, id).Scan(&c)
	return c, err
}

func (t issueTx) OpenBlockers(ctx context.Context, id int64) ([]int64, error) {
	return openBlockersTx(ctx, t.tx, id)
}
