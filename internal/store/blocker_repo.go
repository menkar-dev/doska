package store

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// Чтения для записей журнала о блокерах: все — пачками, запроса на запись нет.
type blockerRepo struct{ q Querier }

type storedEvent struct {
	id              int64
	key, args, text string
}

func (r blockerRepo) events(ctx context.Context, ids []int64) ([]storedEvent, error) {
	var out []storedEvent
	for part := range slices.Chunk(ids, batchRows) {
		q := `SELECT e.id, COALESCE(e.key, ''), COALESCE(e.args, ''), e.text FROM entries e JOIN tasks t ON t.id = e.task_id
			WHERE e.id IN (` + marks(len(part)) + `)`
		args := int64Args(nil, part)
		if vis, va := VisSQL(ctx, "t.project"); vis != "" {
			q += ` AND ` + vis
			args = append(args, va...)
		}
		rows, err := r.q.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var e storedEvent
			if err := rows.Scan(&e.id, &e.key, &e.args, &e.text); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// oldKeys — прежние ключи перенесённых задач.
func (r blockerRepo) oldKeys(ctx context.Context, keys []string) (map[string]int64, error) {
	out := map[string]int64{}
	for part := range slices.Chunk(keys, batchRows) {
		args := make([]any, len(part))
		for i, k := range part {
			args[i] = k
		}
		q := `SELECT k.key, k.task_id FROM task_keys k JOIN tasks t ON t.id = k.task_id WHERE k.key IN (` + marks(len(part)) + `)`
		if vis, va := VisSQL(ctx, "t.project"); vis != "" {
			q += ` AND ` + vis
			args = append(args, va...)
		}
		rows, err := r.q.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k string
			var id int64
			if err := rows.Scan(&k, &id); err != nil {
				rows.Close()
				return nil, err
			}
			out[k] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type visibleRefs struct {
	byID  map[int64]issue.BlockerName
	byKey map[string]issue.BlockerName
}

// Только видимые читающему задачи из названных номером или нынешним ключом.
func (r blockerRepo) tasks(ctx context.Context, ids []int64, prefixes []string, seqs []int64) (visibleRefs, error) {
	out := visibleRefs{map[int64]issue.BlockerName{}, map[string]issue.BlockerName{}}
	scan := func(rows *sql.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var id int64
			var prefix, title string
			var seq sql.NullInt64
			if err := rows.Scan(&id, &prefix, &seq, &title); err != nil {
				return err
			}
			key := ""
			if seq.Valid {
				key = taskKey(prefix, &seq.Int64)
			}
			name := key
			if name == "" {
				name = "#" + strconv.FormatInt(id, 10)
			}
			n := issue.BlockerName{ID: id, Label: name + " «" + ShortTitle(title) + "»"}
			out.byID[id] = n
			if key != "" {
				out.byKey[strings.ToUpper(key)] = n
			}
		}
		return rows.Err()
	}
	const sel = `SELECT t.id, COALESCE(p.prefix, ''), t.seq, t.title FROM tasks t LEFT JOIN projects p ON p.key = t.project WHERE `
	vis, va := VisSQL(ctx, "t.project")
	if vis != "" {
		vis = ` AND ` + vis
	}
	for part := range slices.Chunk(ids, batchRows) {
		rows, err := r.q.QueryContext(ctx, sel+`t.id IN (`+marks(len(part))+`)`+vis, append(int64Args(nil, part), va...)...)
		if err != nil {
			return out, err
		}
		if err := scan(rows); err != nil {
			return out, err
		}
	}
	for i := 0; i < len(seqs); i += batchRows {
		end := min(i+batchRows, len(seqs))
		args := make([]any, 0, 2*(end-i)+len(va))
		for _, p := range prefixes[i:end] {
			args = append(args, p)
		}
		args = append(int64ArgsAfter(args, seqs[i:end]), va...)
		rows, err := r.q.QueryContext(ctx, sel+`p.prefix IN (`+marks(end-i)+`) AND t.seq IN (`+marks(end-i)+`)`+vis, args...)
		if err != nil {
			return out, err
		}
		if err := scan(rows); err != nil {
			return out, err
		}
	}
	return out, nil
}

func int64ArgsAfter(args []any, ids []int64) []any {
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}
