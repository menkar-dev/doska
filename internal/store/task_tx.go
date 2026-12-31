package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// Единственное место, где пишутся tasks, task_tags и task_keys, в том числе для других доменов.
type taskTx struct {
	taskRepo
	tx    *sql.Tx
	stamp func() string
	known *fieldCache
}

var _ issue.TaskTx = taskTx{}

func (s *Store) taskTx(q Querier, tx *sql.Tx) taskTx {
	r := s.taskRepo()
	r.q = q
	return taskTx{r, tx, s.Stamp, &fieldCache{}}
}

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

func (t taskRepo) ParentOf(ctx context.Context, id int64) (int64, error) {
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

func (t taskTx) RecentEvents(ctx context.Context, task int64, limit int) ([]issue.LoggedEvent, error) {
	rows, err := t.q.QueryContext(ctx, `SELECT author, at, COALESCE(key, ''), COALESCE(args, '') FROM entries
		WHERE task_id = ? AND kind = 'event' ORDER BY id DESC LIMIT ?`, task, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.LoggedEvent
	for rows.Next() {
		var e issue.LoggedEvent
		var args string
		if err := rows.Scan(&e.Author, &e.At, &e.Key, &args); err != nil {
			return nil, err
		}
		if args != "" {
			if e.Args, err = unmarshalArgs(args); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (t taskRepo) TaskLabel(ctx context.Context, id int64) string { return taskLabel(ctx, t.q, id) }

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

func (t taskTx) ParentType(ctx context.Context, parent int64) (string, error) {
	if parent == 0 {
		return "", nil
	}
	var pt string
	err := t.q.QueryRowContext(ctx, `SELECT type FROM tasks WHERE id = ?`, parent).Scan(&pt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", taskNotFound(parent)
	}
	return pt, err
}

func (t taskTx) Types(ctx context.Context) (issue.Types, error) { return t.known.dictionary(ctx, t.q) }

func (t taskTx) ProjectTypes(ctx context.Context, project string) (issue.ProjectTypes, error) {
	if set, ok := t.known.sets[project]; ok {
		return set, nil
	}
	set, err := readProjectTypes(ctx, t.q, project)
	if err != nil {
		return set, err
	}
	if t.known.sets == nil {
		t.known.sets = map[string]issue.ProjectTypes{}
	}
	t.known.sets[project] = set
	return set, nil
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

func (t taskTx) Linkable(ctx context.Context, id int64) (bool, error) {
	var n int
	err := t.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks JOIN users u ON u.author = tasks.assignee
		WHERE tasks.id = ? AND tasks.assignee_id IS NULL`, id).Scan(&n)
	return n > 0, err
}

func (t taskTx) LinkAssignee(ctx context.Context, id int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET assignee_id = (SELECT id FROM users WHERE author = tasks.assignee) WHERE id = ?`, id)
	return err
}

func (t taskTx) AssigneeID(ctx context.Context, id int64) (int64, error) {
	var who sql.NullInt64
	err := t.q.QueryRowContext(ctx, `SELECT assignee_id FROM tasks WHERE id = ?`, id).Scan(&who)
	return who.Int64, err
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

func (t taskTx) statusID(ctx context.Context, project, key string) (int64, error) {
	s, err := issue.StatusInProject(ctx, statusRepo{q: t.tx}, project, key)
	return s.ID, err
}

func (t taskTx) statusIDOfTask(ctx context.Context, task int64, key string) (int64, error) {
	var project string
	if err := t.tx.QueryRowContext(ctx, `SELECT project FROM tasks WHERE id = ?`, task).Scan(&project); err != nil {
		return 0, err
	}
	return t.statusID(ctx, project, key)
}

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
	custom := r.Custom
	if custom == "" {
		custom = "{}"
	}
	search, err := t.known.searchDoc(ctx, t.tx, r.Title, r.Description, r.Refs, r.Project, custom)
	if err != nil {
		return 0, err
	}
	sprint, err := t.sprintValue(ctx, r.Sprint, r.NextSprint)
	if err != nil {
		return 0, err
	}
	return InsertID(ctx, t.tx, `INSERT INTO tasks
		(title, description, status_id, project, priority, assignee, refs, due, points, hours, value, rank, search, created_at, updated_at, done_at, type, seq, fix_version, sprint, start_date, custom, author_id)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,(`+accountSQL+`))`,
		r.Title, r.Description, sid, nullStr(r.Project), r.Priority, NormAssignee(r.Assignee),
		r.Refs, due, r.Points, r.Hours, r.Value, r.Rank,
		search, now, now, doneAt, r.Type, r.Seq, r.FixVersion, sprint, start, custom, r.Author)
}

// accountSQL is the account of a signature; a merged agent's one is its main.
const accountSQL = `SELECT COALESCE(p.alias_of, u.id) FROM users u LEFT JOIN agent_profiles p ON p.user_id = u.id WHERE u.author = ?`

func moveAuthor(ctx context.Context, tx *sql.Tx, from, to int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE tasks SET author_id = ? WHERE author_id = ?`, to, from)
	return err
}

func flagInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Исполнители назначаются отдельно.
func (t taskTx) InsertImported(ctx context.Context, author string, rows []issue.ImportRow) ([]int64, error) {
	var by sql.NullInt64
	if err := t.tx.QueryRowContext(ctx, accountSQL, author).Scan(&by); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	status := map[string]int64{}
	ids := make([]int64, 0, len(rows))
	for part := range slices.Chunk(rows, batchRows) {
		args := make([]any, 0, len(part)*16)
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
				searchText(r.Title, r.Description, "", r.Project), r.Created, r.Updated, doneAt, r.Type, r.Seq, version, by)
		}
		// Порядок RETURNING не обещан: номер задачи находится по seq.
		// #nosec G202 -- only placeholders, by the number of rows
		res, err := t.tx.QueryContext(ctx, `INSERT INTO tasks
			(title, description, status_id, project, priority, due, points, rank, search, created_at, updated_at, done_at, type, seq, fix_version, author_id)
			VALUES `+valuesRows(len(part), 16)+` RETURNING id, seq`, args...)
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

// updated_at не сдвигается: дата из источника сохраняется.
func (t taskTx) SetImportedAssignee(ctx context.Context, who string, ids []int64) error {
	for part := range slices.Chunk(ids, batchRows) {
		// #nosec G202 -- only placeholders, by the number of rows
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
		// #nosec G202 -- only placeholders, by the number of rows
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
		// #nosec G202 -- only placeholders, by the number of rows
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_keys(key, task_id) VALUES `+valuesRows(len(part), 2)+
			` ON CONFLICT DO NOTHING`, args...); err != nil {
			return err
		}
	}
	return nil
}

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
	search, err := t.known.searchDoc(ctx, t.tx, n.Title, n.Description, n.Refs, n.Project, n.Custom)
	if err != nil {
		return err
	}
	sprint, err := t.sprintValue(ctx, n.SprintID, n.NextSprint)
	if err != nil {
		return err
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE tasks SET title=?, description=?, status_id=?, project=?, priority=?, assignee=?, refs=?,
		due=?, points=?, hours=?, value=?, search=?, updated_at=?, done_at=?, type=?, seq=?, fix_version=?, sprint=?, remaining_min=?, start_date=?, custom=? WHERE id=?`,
		n.Title, n.Description, sid, nullStr(n.Project), n.Priority, n.Assignee, n.Refs,
		due, n.Points, n.Hours, n.Value, search,
		t.stamp(), doneAt, n.Type, n.Seq, n.FixVersionID, sprint, n.ExplicitMin, start, n.Custom, id)
	return err
}

// Правка была, но полей не изменила.
func (t taskTx) Touch(ctx context.Context, id int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET updated_at = ? WHERE id = ?`, t.stamp(), id)
	return err
}

// found == false — задачи нет.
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

// Сначала временные ключи заведомо выше настоящих, иначе UNIQUE(rank) споткнулся бы о ещё не переписанного соседа. updated_at не трогает.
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

func (t taskTx) SetTaskVersion(ctx context.Context, task int64, to *int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET fix_version = ?, updated_at = ? WHERE id = ?`, to, t.stamp(), task)
	return err
}

func (t taskTx) ClearVersion(ctx context.Context, id int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET fix_version = NULL WHERE fix_version = ?`, id)
	return err
}

func (t taskTx) RetireKeys(ctx context.Context, project, prefix string) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO task_keys(key, task_id)
		SELECT ? || '-' || seq, id FROM tasks WHERE project = ? AND seq IS NOT NULL ON CONFLICT DO NOTHING`, prefix, project)
	return err
}

// dropCustom takes the key out of the values of every issue and says of how many; they are not marked as changed.
func (r fieldTx) dropCustom(ctx context.Context, key string) (int, error) {
	res, err := r.tx.ExecContext(ctx, `UPDATE tasks SET custom = custom - CAST(? AS text) WHERE jsonb_exists(custom, ?)`, key, key)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

func (t taskTx) RemoveProjectTasks(ctx context.Context, key string) error {
	_, err := t.tx.ExecContext(ctx, `DELETE FROM tasks WHERE project = ?`, key)
	return err
}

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

func (t taskTx) TaskProject(ctx context.Context, task int64) (string, error) {
	var project string
	err := t.q.QueryRowContext(ctx, `SELECT COALESCE(project, '') FROM tasks WHERE id = ?`, task).Scan(&project)
	return project, err
}

func (t taskTx) MoveTask(ctx context.Context, task int64, to *int64) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE tasks SET sprint = ?, updated_at = ? WHERE id = ?`, to, t.stamp(), task)
	return err
}

// The value of tasks.sprint: next means the draft.
func (t taskTx) sprintValue(ctx context.Context, sprint *int64, next bool) (any, error) {
	if !next {
		return sprint, nil
	}
	return ensureDraft(ctx, t.tx, t.stamp())
}

// on — into the draft, off — into no sprint.
func (t taskTx) SetNextSprint(ctx context.Context, task int64, on, touch bool) error {
	to, err := t.sprintValue(ctx, nil, on)
	if err != nil {
		return err
	}
	if !touch {
		_, err = t.tx.ExecContext(ctx, `UPDATE tasks SET sprint = ? WHERE id = ?`, to, task)
		return err
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE tasks SET sprint = ?, updated_at = ? WHERE id = ?`, to, t.stamp(), task)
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

func setSearch(ctx context.Context, tx *sql.Tx, id int64, text string) error {
	_, err := tx.ExecContext(ctx, `UPDATE tasks SET search = ? WHERE id = ?`, text, id)
	return err
}

type searchRow struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

func setSearchRows(ctx context.Context, tx *sql.Tx, rows []searchRow) error {
	b, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE tasks SET search = x.text FROM json_to_recordset(CAST(? AS json)) AS x(id bigint, text text)
		WHERE tasks.id = x.id`, string(b))
	return err
}
