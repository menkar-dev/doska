package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/sqlq"
)

const labelSelect = `SELECT l.key, l.name, l.color, l.description, (SELECT COUNT(*) FROM task_tags g WHERE g.tag = l.key) FROM labels l`

// labelRepo — чтения меток: запросы и сборка модели, правил нет. Записей у него нет по типу: пишет только labelTx.
type labelRepo struct{ q Querier }

// labelTx — репозиторий над транзакцией единицы работы: чтения видят её записи, записи идут в неё.
type labelTx struct {
	labelRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.LabelRepo = labelRepo{}
	_ issue.LabelTx   = labelTx{}
)

// LabelRepo — чтения меток для сервисного слоя.
func (s *Store) LabelRepo() issue.LabelRepo { return labelRepo{q: s.DB} }

// Labels — все метки с числом задач. Участнику число — по видимым задачам, а метка, которая стоит
// только на невидимых, не показывается: иначе она выдала бы чужой проект. Неиспользуемая видна всем.
func (r labelRepo) Labels(ctx context.Context) ([]*issue.Label, error) {
	vis := visPart(ctx, sqlq.Const(` AND g.task_id IN (SELECT id FROM tasks WHERE `), sqlq.Const(`project`), sqlq.Const(`)`))
	q := sqlq.Cat(sqlq.Const(`SELECT l.key, l.name, l.color, l.description, (SELECT COUNT(*) FROM task_tags g WHERE g.tag = l.key`), vis,
		sqlq.Const(`), (SELECT COUNT(*) FROM task_tags g WHERE g.tag = l.key) FROM labels l ORDER BY l.key`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*issue.Label{}
	for rows.Next() {
		var l issue.Label
		var all int
		if err := rows.Scan(&l.Key, &l.Name, &l.Color, &l.Description, &l.Usage, &all); err != nil {
			return nil, err
		}
		if l.Usage == 0 && all > 0 {
			continue
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

func (r labelRepo) Label(ctx context.Context, key string) (*issue.Label, bool, error) {
	var l issue.Label
	err := r.q.QueryRowContext(ctx, labelSelect+` WHERE l.key = ?`, key).Scan(&l.Key, &l.Name, &l.Color, &l.Description, &l.Usage)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &l, true, nil
}

// LabelKeys — ключи меток для отказа «нет такой метки»; участнику — те же, что в Labels.
func (r labelRepo) LabelKeys(ctx context.Context) ([]string, error) {
	if !issue.SeesAll(ctx) {
		ls, err := r.Labels(ctx)
		keys := make([]string, len(ls))
		for i, l := range ls {
			keys[i] = l.Key
		}
		return keys, err
	}
	return StringList(ctx, r.q, `SELECT key FROM labels ORDER BY key`)
}

// LabelSeen — то же правило видимости, что в Labels: скрыта метка, которая стоит только на невидимых задачах.
func (r labelTx) LabelSeen(ctx context.Context, key string) (exists, seen bool, err error) {
	vis := visPart(ctx, sqlq.Const(` AND g.task_id IN (SELECT id FROM tasks WHERE `), sqlq.Const(`project`), sqlq.Const(`)`))
	q := sqlq.Cat(sqlq.Const(`SELECT CASE WHEN EXISTS (SELECT 1 FROM task_tags g WHERE g.tag = l.key`), vis,
		sqlq.Const(`) OR NOT EXISTS (SELECT 1 FROM task_tags g WHERE g.tag = l.key) THEN 1 ELSE 0 END FROM labels l WHERE l.key = `), sqlq.Arg(key))
	var n int
	err = r.q.QueryRowContext(ctx, q.SQL(), q.Args()...).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, n == 1, err
}

func (r labelRepo) LabelNames(ctx context.Context) ([]issue.Label, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT key, name FROM labels`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.Label
	for rows.Next() {
		var l issue.Label
		if err := rows.Scan(&l.Key, &l.Name); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LabelTasks читает task_tags и task_state: чтение соединяет домены, записи в них — у домена задач.
func (r labelRepo) LabelTasks(ctx context.Context, key string, archived bool) ([]int64, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT tt.task_id FROM task_tags tt JOIN task_state st ON st.task_id = tt.task_id
		WHERE tt.tag = ? AND st.project_archived = ? ORDER BY tt.task_id`, key, archived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r labelTx) InsertLabel(ctx context.Context, key, name, color, description string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO labels(key, name, color, description, created_at) VALUES (?,?,?,?,?)`,
		key, name, color, description, r.stamp())
	return err
}

func (r labelTx) InsertQuickLabel(ctx context.Context, key string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO labels(key, name, created_at) VALUES (?,?,?)`, key, key, r.stamp())
	return err
}

func (r labelTx) SaveLabel(ctx context.Context, key, name, color, description string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE labels SET name = ?, color = ?, description = ? WHERE key = ?`, name, color, description, key)
	return err
}

func (r labelTx) RemoveLabel(ctx context.Context, key string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM labels WHERE key = ?`, key)
	return err
}
