package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// taskTx — репозиторий задач над транзакцией единицы работы: чтения видят её записи, записи идут в неё. Единственное
// место, где пишутся tasks, task_tags и task_keys; решений здесь нет (internal/issue). Записи, которые делают
// в задачах другие домены (версии, проекты, метки, спринты, учёт времени, переезд процесса), лежат тут же.
type taskTx struct {
	taskRepo
	tx    *sql.Tx
	stamp func() string
}

var _ issue.TaskTx = taskTx{}

func (s *Store) taskTx(q Querier, tx *sql.Tx) taskTx {
	r := s.taskRepo()
	r.q = q
	return taskTx{r, tx, s.Stamp}
}

// Чтения единицы работы.

func (t taskTx) Current(ctx context.Context, id int64) (*issue.State, error) {
	cur, err := getTx(ctx, t.q, id)
	if err != nil {
		return nil, err
	}
	return cur.State(), nil
}

func (t taskTx) Snapshot(ctx context.Context, id int64) (*Task, error) {
	b, err := getTx(ctx, t.q, id)
	if err == nil {
		err = t.decorateIn(ctx, t.q, []*Task{b})
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (t taskTx) Preview(ctx context.Context, ids []int64) ([]*Task, error) {
	var tasks []*Task
	for _, id := range ids {
		task, err := getTx(ctx, t.q, id)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err := t.decorateIn(ctx, t.q, tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

func (t taskTx) Tags(ctx context.Context, id int64) ([]string, error) {
	rows, err := t.q.QueryContext(ctx, `SELECT tag FROM task_tags WHERE task_id = ? ORDER BY tag`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		out = append(out, tag)
	}
	return out, rows.Err()
}

func (t taskTx) ParentOf(ctx context.Context, id int64) (int64, error) {
	var parent int64
	err := t.q.QueryRowContext(ctx, `SELECT src FROM task_links WHERE kind = 'parent' AND dst = ?`, id).Scan(&parent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return parent, nil
}

func (t taskTx) LastAuthor(ctx context.Context, id int64) string {
	var who string
	t.q.QueryRowContext(ctx, `SELECT author FROM entries WHERE task_id = ? ORDER BY id DESC LIMIT 1`, id).Scan(&who)
	return who
}

func (t taskTx) TaskLabel(ctx context.Context, id int64) string { return taskLabel(ctx, t.q, id) }

// LinkTarget — задача есть (иначе NotFound) и в каком она проекте и архиве.
func (t taskTx) LinkTarget(ctx context.Context, id int64) (issue.LinkTarget, error) {
	task, err := getTx(ctx, t.q, id)
	if err != nil {
		return issue.LinkTarget{}, err
	}
	return issue.LinkTarget{Project: task.Project, Archived: task.ProjectArchived}, nil
}

func (t taskTx) Category(ctx context.Context, id int64) (string, error) {
	var c string
	err := t.q.QueryRowContext(ctx, `SELECT category FROM task_state WHERE task_id = ?`, id).Scan(&c)
	return c, err
}

func (t taskTx) OpenBlockers(ctx context.Context, id int64) ([]int64, error) {
	return openBlockersTx(ctx, t.tx, id)
}

// DefaultChildType — тип новой задачи, заведённой с родителем: в эпике — задача, под задачей — подзадача.
func (t taskTx) DefaultChildType(ctx context.Context, parent int64) (string, error) {
	if parent == 0 {
		return "task", nil
	}
	var pt string
	err := t.q.QueryRowContext(ctx, `SELECT type FROM tasks WHERE id = ?`, parent).Scan(&pt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", taskNotFound(parent)
	}
	if err != nil {
		return "", err
	}
	if pt == "epic" {
		return "task", nil
	}
	return "subtask", nil
}

func (t taskTx) SprintOf(ctx context.Context, id int64) (*int64, bool, error) {
	var cur sql.NullInt64
	err := t.q.QueryRowContext(ctx, `SELECT sprint FROM tasks WHERE id = ?`, id).Scan(&cur)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !cur.Valid {
		return nil, true, nil
	}
	return &cur.Int64, true, nil
}

func (t taskTx) NextRank(ctx context.Context) (string, error) {
	var last sql.NullString
	if err := t.q.QueryRowContext(ctx, `SELECT MAX(rank) FROM tasks`).Scan(&last); err != nil {
		return "", err
	}
	return issue.RankAfter(last.String), nil
}

func (t taskTx) NeighborRank(ctx context.Context, rank string, except int64, below bool) (string, error) {
	var nb sql.NullString
	var err error
	if below {
		err = t.q.QueryRowContext(ctx, `SELECT MAX(rank) FROM tasks WHERE rank < ? AND id <> ?`, rank, except).Scan(&nb)
	} else {
		err = t.q.QueryRowContext(ctx, `SELECT MIN(rank) FROM tasks WHERE rank > ? AND id <> ?`, rank, except).Scan(&nb)
	}
	return nb.String, err
}

// Записи.

// statusID — номер статуса по ключу в процессе проекта; нет проекта или ключа — отказ записи.
func (t taskTx) statusID(ctx context.Context, project, key string) (int64, error) {
	s, err := issue.StatusInProject(ctx, statusRepo{q: t.tx}, project, key)
	return s.ID, err
}

// statusIDOfTask — то же для проекта, в котором задача лежит сейчас.
func (t taskTx) statusIDOfTask(ctx context.Context, task int64, key string) (int64, error) {
	var project string
	if err := t.tx.QueryRowContext(ctx, `SELECT project FROM tasks WHERE id = ?`, task).Scan(&project); err != nil {
		return 0, err
	}
	return t.statusID(ctx, project, key)
}

// Insert пишет строку задачи; поиск и «нет проекта» выводятся из полей.
func (t taskTx) Insert(ctx context.Context, r issue.Row) (int64, error) {
	sid, err := t.statusID(ctx, r.Project, r.Status)
	if err != nil {
		return 0, err
	}
	now := t.stamp()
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
		(title, description, status_id, project, priority, assignee, refs, due, points, hours, value, rank, search, created_at, updated_at, done_at, type, seq, fix_version, sprint, start_date, next_sprint)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Title, r.Description, sid, t.d.noProject(r.Project), r.Priority, NormAssignee(r.Assignee),
		r.Refs, due, r.Points, r.Hours, r.Value, r.Rank,
		searchText(r.Title, r.Description, r.Refs, r.Project), now, now, doneAt, r.Type, r.Seq, r.FixVersion, r.Sprint, start, flagInt(r.NextSprint))
}

func flagInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// InsertImported — строки импортированных задач одного проекта: статус и даты из источника, исполнители
// назначаются отдельно.
func (t taskTx) InsertImported(ctx context.Context, rows []issue.ImportRow) ([]int64, error) {
	status := map[string]int64{}
	ids := make([]int64, 0, len(rows))
	for part := range slices.Chunk(rows, batchRows) {
		args := make([]any, 0, len(part)*15)
		for _, r := range part {
			sid, ok := status[r.Status]
			if !ok {
				var err error
				if sid, err = t.statusID(ctx, r.Project, r.Status); err != nil {
					return nil, err
				}
				status[r.Status] = sid
			}
			var doneAt, due, version any
			if r.Version != 0 {
				version = r.Version
			}
			if r.Done != "" {
				doneAt = r.Done
			}
			if r.Due != "" {
				due = r.Due
			}
			args = append(args, r.Title, r.Description, sid, r.Project, r.Priority, due, r.Points, r.Rank,
				searchText(r.Title, r.Description, "", r.Project), r.Created, r.Updated, doneAt, r.Type, r.Seq, version)
		}
		// Порядок RETURNING не обещан: номер задачи находится по seq.
		res, err := t.tx.QueryContext(ctx, `INSERT INTO tasks
			(title, description, status_id, project, priority, due, points, rank, search, created_at, updated_at, done_at, type, seq, fix_version)
			VALUES `+valuesRows(len(part), 15)+` RETURNING id, seq`, args...)
		if err != nil {
			return nil, err
		}
		bySeq := make(map[int64]int64, len(part))
		for res.Next() {
			var id, seq int64
			if err := res.Scan(&id, &seq); err != nil {
				res.Close()
				return nil, err
			}
			bySeq[seq] = id
		}
		if err := res.Err(); err != nil {
			return nil, err
		}
		for _, r := range part {
			ids = append(ids, bySeq[r.Seq])
		}
	}
	return ids, nil
}

// SetImportedAssignee назначает исполнителя, не сдвигая updated_at: дата из источника сохраняется.
func (t taskTx) SetImportedAssignee(ctx context.Context, who string, ids []int64) error {
	for part := range slices.Chunk(ids, batchRows) {
		if _, err := t.tx.ExecContext(ctx, `UPDATE tasks SET assignee = ? WHERE id IN (`+marks(len(part))+`)`,
			int64Args(NormAssignee(who), part)...); err != nil {
			return err
		}
	}
	return nil
}

func (t taskTx) AddImportedTags(ctx context.Context, tags []issue.ImportTag) error {
	for part := range slices.Chunk(tags, batchRows) {
		args := make([]any, 0, len(part)*2)
		for _, x := range part {
			args = append(args, x.Task, x.Tag)
		}
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_tags(task_id, tag) VALUES `+valuesRows(len(part), 2), args...); err != nil {
			return err
		}
	}
	return nil
}

func (t taskTx) RememberKeys(ctx context.Context, keys []issue.KeyAlias) error {
	for part := range slices.Chunk(keys, batchRows) {
		args := make([]any, 0, len(part)*2)
		for _, k := range part {
			args = append(args, k.Key, k.Task)
		}
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_keys(key, task_id) VALUES `+valuesRows(len(part), 2)+
			` ON CONFLICT DO NOTHING`, args...); err != nil {
			return err
		}
	}
	return nil
}

// Save пишет строку задачи целиком; поиск и «нет проекта» выводятся из полей.
func (t taskTx) Save(ctx context.Context, id int64, n issue.State) error {
	sid, err := t.statusID(ctx, n.Project, n.Status)
	if err != nil {
		return err
	}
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
	_, err = t.tx.ExecContext(ctx, `UPDATE tasks SET title=?, description=?, status_id=?, project=?, priority=?, assignee=?, refs=?,
		due=?, points=?, hours=?, value=?, search=?, updated_at=?, done_at=?, type=?, seq=?, fix_version=?, sprint=?, remaining_min=?, start_date=?, custom=?, next_sprint=? WHERE id=?`,
		n.Title, n.Description, sid, t.d.noProject(n.Project), n.Priority, n.Assignee, n.Refs,
		due, n.Points, n.Hours, n.Value, searchText(n.Title, n.Description, n.Refs, n.Project),
		t.stamp(), doneAt, n.Type, n.Seq, n.FixVersionID, n.SprintID, n.ExplicitMin, start, n.Custom, flagInt(n.NextSprint), id)
	return err
}

// Touch сдвигает updated_at: правка была, но полей не изменила (комментарий, связь, событие журнала).
func (t taskTx) Touch(ctx context.Context, id int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET updated_at = ? WHERE id = ?`, t.stamp(), id)
	return err
}

// TouchAt сдвигает updated_at задачи на заданный момент; found == false — задачи нет.
func (t taskTx) TouchAt(ctx context.Context, id int64, at string) (bool, error) {
	res, err := t.tx.ExecContext(ctx, `UPDATE tasks SET updated_at = ? WHERE id = ?`, at, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (t taskTx) SetRank(ctx context.Context, id int64, rank string) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET rank = ?, updated_at = ? WHERE id = ?`, rank, t.stamp(), id)
	return err
}

// Rebalance раздаёт всем задачам короткие равномерные ранги в прежнем порядке. Сначала всем — временные ключи
// заведомо выше любых настоящих (иначе UNIQUE(rank) споткнулся бы о ещё не переписанного соседа), потом
// окончательные. Ранг — служебное поле: в журнал не пишется, updated_at не трогает.
func (t taskTx) Rebalance(ctx context.Context) error {
	rows, err := t.tx.QueryContext(ctx, `SELECT id FROM tasks ORDER BY rank`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		tmp := strings.Repeat("z", issue.RankMaxLen+8) + strconv.FormatInt(id, 36) + "1"
		if _, err := t.tx.ExecContext(ctx, `UPDATE tasks SET rank = ? WHERE id = ?`, tmp, id); err != nil {
			return err
		}
	}
	for i, k := range issue.SpacedRanks(len(ids)) {
		if _, err := t.tx.ExecContext(ctx, `UPDATE tasks SET rank = ? WHERE id = ?`, k, ids[i]); err != nil {
			return err
		}
	}
	return nil
}

func (t taskTx) AddTags(ctx context.Context, id int64, tags []string) error {
	for _, tag := range tags {
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, tag); err != nil {
			return err
		}
	}
	return nil
}

func (t taskTx) ReplaceTags(ctx context.Context, id int64, tags []string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM task_tags WHERE task_id = ?`, id); err != nil {
		return err
	}
	return t.AddTags(ctx, id, tags)
}

// RememberKey кладёт прежний ключ в task_keys: он находит задачу и после переноса.
func (t taskTx) RememberKey(ctx context.Context, key string, id int64) error {
	if key == "" {
		return nil
	}
	_, err := t.tx.ExecContext(ctx, `INSERT INTO task_keys(key, task_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, key, id)
	return err
}

func (t taskTx) Savepoint(ctx context.Context) error {
	_, err := t.tx.ExecContext(ctx, `SAVEPOINT bulk_one`)
	return err
}

func (t taskTx) RollbackToSavepoint(ctx context.Context) error {
	_, err := t.tx.ExecContext(ctx, `ROLLBACK TO bulk_one`)
	return err
}

func (t taskTx) ReleaseSavepoint(ctx context.Context) error {
	_, err := t.tx.ExecContext(ctx, `RELEASE bulk_one`)
	return err
}

// Записи по просьбе других доменов.

// Переезд процесса (MoveOps).

func (t taskTx) ClosedSprintOf(ctx context.Context, task int64) (string, bool, error) {
	var name string
	err := t.q.QueryRowContext(ctx, `SELECT sp.name FROM tasks t JOIN sprints sp ON sp.id = t.sprint WHERE t.id = ? AND sp.state = 'closed'`, task).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

func (t taskTx) SetStatus(ctx context.Context, task int64, status string, doneAt *string) error {
	sid, err := t.statusIDOfTask(ctx, task, status)
	if err != nil {
		return err
	}
	var done any
	if doneAt != nil {
		done = *doneAt
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE tasks SET status_id = ?, done_at = ?, updated_at = ? WHERE id = ?`, sid, done, t.stamp(), task)
	return err
}

// RemapStatuses — задачи проекта, чей статус стоит в процессе from, переходят на статус с тем же ключом в процессе to
// (там, где такой есть).
func (t taskTx) RemapStatuses(ctx context.Context, project string, from, to int64) error {
	if from == to {
		return nil
	}
	layer := statusRepo{q: t.tx}
	old, err := layer.OfWorkflow(ctx, from)
	if err != nil {
		return err
	}
	next, err := layer.OfWorkflow(ctx, to)
	if err != nil {
		return err
	}
	ids := make(map[string]int64, len(next))
	for _, s := range next {
		ids[s.Key] = s.ID
	}
	for _, s := range old {
		if id, ok := ids[s.Key]; ok {
			if _, err := t.tx.ExecContext(ctx, `UPDATE tasks SET status_id = ? WHERE project = ? AND status_id = ?`, id, project, s.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t taskTx) DetachSprint(ctx context.Context, task int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET sprint = NULL WHERE id = ?`, task)
	return err
}

// Версии (VersionTaskOps).

func (t taskTx) SetTaskVersion(ctx context.Context, task int64, to *int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET fix_version = ?, updated_at = ? WHERE id = ?`, to, t.stamp(), task)
	return err
}

func (t taskTx) ClearVersion(ctx context.Context, id int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET fix_version = NULL WHERE fix_version = ?`, id)
	return err
}

// Проекты (ProjectTaskOps): история ключей и каскад удаления.

func (t taskTx) RetireKeys(ctx context.Context, project, prefix string) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO task_keys(key, task_id)
		SELECT ? || '-' || seq, id FROM tasks WHERE project = ? AND seq IS NOT NULL ON CONFLICT DO NOTHING`, prefix, project)
	return err
}

// RemoveProjectTasks — каскад удаления проекта: его задачи уходят с ним одной транзакцией.
func (t taskTx) RemoveProjectTasks(ctx context.Context, key string) error {
	_, err := t.tx.ExecContext(ctx, `DELETE FROM tasks WHERE project = ?`, key)
	return err
}

// Метки (LabelTaskOps).

func (t taskTx) Retag(ctx context.Context, task int64, from, into string) error {
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_tags(task_id, tag) VALUES (?, ?) ON CONFLICT DO NOTHING`, task, into); err != nil {
		return err
	}
	_, err := t.tx.ExecContext(ctx, `DELETE FROM task_tags WHERE task_id = ? AND tag = ?`, task, from)
	return err
}

func (t taskTx) RemoveTag(ctx context.Context, task int64, tag string) error {
	_, err := t.tx.ExecContext(ctx, `DELETE FROM task_tags WHERE task_id = ? AND tag = ?`, task, tag)
	return err
}

// Учёт времени (WorklogTaskOps): остаток в минутах.

func (t taskTx) WorkTask(ctx context.Context, id int64) (issue.WorkTask, error) {
	task, err := getTx(ctx, t.q, id)
	if err != nil {
		return issue.WorkTask{}, err
	}
	return issue.WorkTask{Project: task.Project, Handle: task.Handle(), Archived: task.ProjectArchived, Remaining: task.RemainingMin, Explicit: task.ExplicitMin}, nil
}

func (t taskTx) SetRemaining(ctx context.Context, task int64, minutes *int) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET remaining_min = ?, updated_at = ? WHERE id = ?`, minutes, t.stamp(), task)
	return err
}

// Спринты (SprintTaskTx): статус и спринт задачи при завершении и удалении спринта.

func (t taskTx) TaskProject(ctx context.Context, task int64) (string, error) {
	var project string
	err := t.q.QueryRowContext(ctx, `SELECT COALESCE(project, '') FROM tasks WHERE id = ?`, task).Scan(&project)
	return project, err
}

func (t taskTx) MoveTask(ctx context.Context, task int64, to *int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET sprint = ?, next_sprint = 0, updated_at = ? WHERE id = ?`, to, t.stamp(), task)
	return err
}

func (t taskTx) SetNextSprint(ctx context.Context, task int64, on, touch bool) error {
	if !touch {
		_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET next_sprint = ? WHERE id = ?`, flagInt(on), task)
		return err
	}
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET next_sprint = ?, updated_at = ? WHERE id = ?`, flagInt(on), t.stamp(), task)
	return err
}

func (t taskTx) SetSprintStatus(ctx context.Context, task int64, status string) error {
	sid, err := t.statusIDOfTask(ctx, task, status)
	if err != nil {
		return err
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE tasks SET status_id = ? WHERE id = ?`, sid, task)
	return err
}

func (t taskTx) DetachAll(ctx context.Context, sprint int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET sprint = NULL WHERE sprint = ?`, sprint)
	return err
}
