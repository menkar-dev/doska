package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/i18n"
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
	return r.s.Write(ctx, func(tx Tx) error { return fn(issueTx{r.s, tx, ctx}) })
}

type issueTx struct {
	s   *Store
	tx  *sql.Tx
	ctx context.Context
}

// Insert пишет строку задачи; поиск и «нет проекта» выводятся из полей.
func (t issueTx) Insert(r issue.Row) (int64, error) {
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
	return InsertID(t.tx, `INSERT INTO tasks
		(title, description, status, project, priority, assignee, refs, due, points, hours, value, rank, search, created_at, updated_at, done_at, type, seq, fix_version, sprint, start_date)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Title, r.Description, r.Status, t.s.Dialect.noProject(r.Project), r.Priority, NormAssignee(r.Assignee),
		r.Refs, due, r.Points, r.Hours, r.Value, r.Rank,
		searchText(r.Title, r.Description, r.Refs, r.Project), now, now, doneAt, r.Type, r.Seq, r.FixVersion, r.Sprint, start)
}

func (t issueTx) NextRank() (string, error) {
	var last sql.NullString
	if err := t.tx.QueryRow(`SELECT MAX(rank) FROM tasks`).Scan(&last); err != nil {
		return "", err
	}
	return rankAfter(last.String), nil
}

func (t issueTx) RankOverflow(rank string) bool { return len(rank) > rankMaxLen }

func (t issueTx) Rebalance() error { return rebalanceTx(t.tx) }

func (t issueTx) EnsureLabels(tags []string, create bool, author string) error {
	return t.s.ensureLabels(t.tx, tags, create, author)
}

func (t issueTx) AddTags(id int64, tags []string) error {
	for _, tag := range tags {
		if _, err := t.tx.Exec(`INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, tag); err != nil {
			return err
		}
	}
	return nil
}

func (t issueTx) LogCreated(id int64, author string, c issue.Created) (int64, error) {
	var why Paren
	if c.ViaSprint {
		why = Paren{i18n.Key("ev.why_sprint")}
	}
	msg := ev("ev.created", Typ(c.Type), stOf(c.Workflow, c.Status), why)
	if c.Points != nil {
		msg = ev("ev.created_sp", Typ(c.Type), stOf(c.Workflow, c.Status), why, *c.Points)
	}
	return t.s.logIDTx(t.tx, id, author, msg)
}

func (t issueTx) Mention(id, entry int64, author, text string) error {
	return t.s.mentionTx(t.tx, id, entry, author, text, "")
}

func (t issueTx) LogEvents(id int64, author string, events []i18n.M) error {
	for _, e := range events {
		if err := t.s.logTx(t.tx, id, author, e); err != nil {
			return err
		}
	}
	return nil
}

func (t issueTx) Link(id int64, kind string, other int64, author string) error {
	return t.s.linkTx(t.tx, id, kind, other, author)
}

func (t issueTx) TypeConflict(id int64) error { return typeConflict(t.tx, id) }

// CheckUpdate — права на запись в задачу, проект назначения и нового родителя.
func (r issueRepo) CheckUpdate(ctx context.Context, id int64, p issue.Patch) error {
	if err := r.s.canWriteTask(ctx, id); err != nil {
		return err
	}
	return r.s.checkPatchTargets(ctx, p)
}

// Save пишет строку задачи целиком; поиск и «нет проекта» выводятся из полей.
func (t issueTx) Save(id int64, n issue.State) error {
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
	_, err := t.tx.Exec(`UPDATE tasks SET title=?, description=?, status=?, project=?, priority=?, assignee=?, refs=?,
		due=?, points=?, hours=?, value=?, search=?, updated_at=?, done_at=?, type=?, seq=?, fix_version=?, sprint=?, remaining_min=?, start_date=?, custom=? WHERE id=?`,
		n.Title, n.Description, n.Status, t.s.Dialect.noProject(n.Project), n.Priority, n.Assignee, n.Refs,
		due, n.Points, n.Hours, n.Value, searchText(n.Title, n.Description, n.Refs, n.Project),
		t.s.Stamp(), doneAt, n.Type, n.Seq, n.FixVersionID, n.SprintID, n.ExplicitMin, start, n.Custom, id)
	return err
}

// Touch сдвигает updated_at: правка была, но полей не изменила (комментарий, связь).
func (t issueTx) Touch(id int64) error {
	_, err := t.tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, t.s.Stamp(), id)
	return err
}

func (t issueTx) ReplaceTags(id int64, tags []string) error {
	if _, err := t.tx.Exec(`DELETE FROM task_tags WHERE task_id = ?`, id); err != nil {
		return err
	}
	return t.AddTags(id, tags)
}

func (t issueTx) LogEntry(id int64, author string, e i18n.M) (int64, error) {
	return t.s.logIDTx(t.tx, id, author, e)
}

func (t issueTx) MentionChange(id, entry int64, author, text, prev string) error {
	return t.s.mentionTx(t.tx, id, entry, author, text, prev)
}

// RememberKey кладёт прежний ключ в task_keys: он находит задачу и после переноса.
func (t issueTx) RememberKey(key string, id int64) error { return rememberKey(t.tx, key, id) }

// RemoveParent снимает связь с родителем: событие пишется и ему, его проект в архиве — отказ,
// как у DELETE …/links.
func (t issueTx) RemoveParent(parent, id int64, author string) error {
	if err := linkable(t.tx, parent); err != nil {
		return err
	}
	if _, err := t.tx.Exec(`DELETE FROM task_links WHERE kind = 'parent' AND src = ? AND dst = ?`, parent, id); err != nil {
		return err
	}
	onSrc, onDst := linkPhrases(t.tx, "parent", parent, id)
	if err := t.s.touchLog(t.tx, parent, author, ev("ev.link_removed", onSrc)); err != nil {
		return err
	}
	return t.s.touchLog(t.tx, id, author, ev("ev.link_removed", onDst))
}

func (t issueTx) AddComment(id int64, author, text string) error {
	_, err := t.s.commentTx(t.tx, id, author, text)
	return err
}

// BlockerChanged — закрытие или открытие задачи сдвигает блокеры тех, кого она держит.
func (t issueTx) BlockerChanged(id int64, closed bool, author string) error {
	return t.s.blockerChanged(t.tx, id, closed, author)
}
