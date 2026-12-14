package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
)

// NewTask — вход создания; правила и сценарий живут в internal/issue, здесь только запись.
type NewTask = issue.NewTask

// Issues — репозиторий задач для сценариев сервиса.
func (s *Store) Issues() issue.Repo { return issueRepo{s} }

type issueRepo struct{ s *Store }

// CheckWrite — права на запись в проект, родителя и блокирующие задачи.
func (r issueRepo) CheckWrite(ctx context.Context, project string, parent int64, blockedBy []int64) error {
	if err := requireWrite(ctx, project); err != nil {
		return err
	}
	if parent != 0 {
		if err := r.s.canWriteTask(ctx, parent); err != nil {
			return err
		}
	}
	return r.s.writeIDs(ctx, blockedBy...)
}

func (r issueRepo) Write(ctx context.Context, fn func(issue.Tx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(newIssueTx(r.s, tx)) })
}

type issueTx struct {
	s  *Store
	tx *sql.Tx
	// Правила записи в проект, выбора версии, спринта, задачи и меток — в internal/issue; здесь они гоняются
	// над чтениями этой же единицы работы.
	issue.Rules
}

func newIssueTx(s *Store, tx *sql.Tx) issueTx {
	t := issueTx{s: s, tx: tx}
	var q Querier = s.DB
	if tx != nil {
		q = tx
	}
	t.Rules = issue.Rules{R: adminUnit{t, q}}
	return t
}

// Insert пишет строку задачи; поиск и «нет проекта» выводятся из полей.
func (t issueTx) Insert(ctx context.Context, r issue.Row) (int64, error) {
	now := t.s.Stamp()
	var doneAt, due, start any
	if r.Done {
		doneAt = now
	}
	if r.Due != "" {
		due = r.Due
	}
	if r.Start != "" {
		start = r.Start
	}
	return InsertID(ctx, t.tx, `INSERT INTO tasks
		(title, description, status, project, priority, assignee, refs, due, points, hours, value, rank, search, created_at, updated_at, done_at, type, seq, fix_version, sprint, start_date)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Title, r.Description, r.Status, t.s.Dialect.noProject(r.Project), r.Priority, NormAssignee(r.Assignee),
		r.Refs, due, r.Points, r.Hours, r.Value, r.Rank,
		searchText(r.Title, r.Description, r.Refs, r.Project), now, now, doneAt, r.Type, r.Seq, r.FixVersion, r.Sprint, start)
}

func (t issueTx) NextRank(ctx context.Context) (string, error) {
	var last sql.NullString
	if err := t.tx.QueryRowContext(ctx, `SELECT MAX(rank) FROM tasks`).Scan(&last); err != nil {
		return "", err
	}
	return issue.RankAfter(last.String), nil
}

func (t issueTx) RankOverflow(rank string) bool { return issue.RankOverflow(rank) }

func (t issueTx) Rebalance(ctx context.Context) error { return rebalanceTx(ctx, t.tx) }

func (t issueTx) AddTags(ctx context.Context, id int64, tags []string) error {
	for _, tag := range tags {
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, tag); err != nil {
			return err
		}
	}
	return nil
}

// Emit пишет побочные эффекты сценария: обработчики — в internal/issue, записи — здесь.
func (t issueTx) Emit(ctx context.Context, e issue.Event) error {
	return t.s.effects(t.tx).Emit(ctx, e)
}

// CheckUpdate — права на запись в задачу, проект назначения и нового родителя.
func (r issueRepo) CheckUpdate(ctx context.Context, id int64, p issue.Patch) error {
	if err := r.s.canWriteTask(ctx, id); err != nil {
		return err
	}
	return r.s.checkPatchTargets(ctx, p)
}

// Save пишет строку задачи целиком; поиск и «нет проекта» выводятся из полей.
func (t issueTx) Save(ctx context.Context, id int64, n issue.State) error {
	var due, doneAt, start any
	if n.Due != "" {
		due = n.Due
	}
	if n.Start != "" {
		start = n.Start
	}
	if n.DoneAt != "" {
		doneAt = n.DoneAt
	}
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET title=?, description=?, status=?, project=?, priority=?, assignee=?, refs=?,
		due=?, points=?, hours=?, value=?, search=?, updated_at=?, done_at=?, type=?, seq=?, fix_version=?, sprint=?, remaining_min=?, start_date=?, custom=? WHERE id=?`,
		n.Title, n.Description, n.Status, t.s.Dialect.noProject(n.Project), n.Priority, n.Assignee, n.Refs,
		due, n.Points, n.Hours, n.Value, searchText(n.Title, n.Description, n.Refs, n.Project),
		t.s.Stamp(), doneAt, n.Type, n.Seq, n.FixVersionID, n.SprintID, n.ExplicitMin, start, n.Custom, id)
	return err
}

// Touch сдвигает updated_at: правка была, но полей не изменила (комментарий, связь).
func (t issueTx) Touch(ctx context.Context, id int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET updated_at = ? WHERE id = ?`, t.s.Stamp(), id)
	return err
}

func (t issueTx) ReplaceTags(ctx context.Context, id int64, tags []string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM task_tags WHERE task_id = ?`, id); err != nil {
		return err
	}
	return t.AddTags(ctx, id, tags)
}

// RememberKey кладёт прежний ключ в task_keys: он находит задачу и после переноса.
func (t issueTx) RememberKey(ctx context.Context, key string, id int64) error {
	return rememberKey(ctx, t.tx, key, id)
}
