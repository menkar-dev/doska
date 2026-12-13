package store

import (
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Чтения, на которых сценарии создания и правки принимают решения; сами решения — в internal/issue.

// Правила записи в проект, выбора версии и меток — в internal/issue; порт сценариев создания и правки
// сводит их с чтениями этой единицы работы.
func (t issueTx) rules() adminUnit { return adminUnit{t, t.tx} }

func (t issueTx) ProjectWritable(project string) error {
	return issue.CheckProjectWritable(t.rules(), project)
}

func (t issueTx) Workflow(project string) (*workflow.Workflow, error) {
	return workflowOf(t.tx, project)
}

func (t issueTx) DefaultChildType(parent int64) (string, error) {
	return defaultChildType(t.tx, parent)
}

func (t issueTx) NextSeq(project string) (*int64, error) { return nextSeq(t.tx, project) }

func (t issueTx) ResolveVersion(project, ref string) (*int64, error) {
	return issue.ResolveVersion(t.rules(), project, ref)
}

func (t issueTx) OpenVersion(id *int64) error { return issue.OpenVersion(t.rules(), id) }

func (t issueTx) ResolveSprint(ref string) (*int64, error) { return resolveSprint(t.tx, ref) }

func (t issueTx) Author(a string) string { return authorOr(a) }

func (t issueTx) Stamp() string { return t.s.Stamp() }

// Current — задача, какой её видит правка.
func (t issueTx) Current(id int64) (*issue.State, error) {
	cur, err := getTx(t.tx, id)
	if err != nil {
		return nil, err
	}
	return cur.State(), nil
}

// Snapshot — задача «до» с вычисляемыми полями, для ответа адаптера.
func (t issueTx) Snapshot(id int64) (any, error) {
	b, err := getTx(t.tx, id)
	if err == nil {
		err = t.s.decorateIn(t.ctx, t.tx, []*Task{b})
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

// LastAuthor — автор последней записи журнала задачи; пусто, если её нет.
func (t issueTx) LastAuthor(id int64) string {
	var who string
	t.tx.QueryRow(`SELECT author FROM entries WHERE task_id = ? ORDER BY id DESC LIMIT 1`, id).Scan(&who)
	return who
}

func (t issueTx) Tags(id int64) ([]string, error) { return tagsTx(t.tx, id) }

func (t issueTx) WorkflowByID(id int64) (*workflow.Workflow, error) { return LoadWorkflow(t.tx, id) }

// KeyOf — ключ задачи в проекте по номеру: префикс проекта и номер.
func (t issueTx) KeyOf(project string, seq *int64) (string, error) {
	var prefix string
	if project != "" {
		if err := t.tx.QueryRow(`SELECT COALESCE(prefix, '') FROM projects WHERE key = ?`, project).Scan(&prefix); err != nil {
			return "", err
		}
	}
	return taskKey(prefix, seq), nil
}

// VersionName — имя версии для журнала; «—», если версии не прочитать.
func (t issueTx) VersionName(id int64) string {
	name := "—"
	t.tx.QueryRow(`SELECT name FROM versions WHERE id = ?`, id).Scan(&name)
	return name
}

func (t issueTx) SprintName(id int64) string {
	var n string
	t.tx.QueryRow(`SELECT name FROM sprints WHERE id = ?`, id).Scan(&n)
	return n
}

func (t issueTx) ResolveRef(ref string) (int64, error) { return ResolveRef(t.tx, ref) }

// ParentOf — родитель по связи subtask_of; 0, если его нет.
func (t issueTx) ParentOf(id int64) (int64, error) {
	var parent int64
	err := t.tx.QueryRow(`SELECT src FROM task_links WHERE kind = 'parent' AND dst = ?`, id).Scan(&parent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return parent, nil
}

// ApplyChecks — новые пункты списков задачи и события журнала по правкам запроса.
func (t issueTx) ApplyChecks(project, custom string, ops map[string]issue.ChecklistOps, author string) (string, []i18n.M, error) {
	return applyChecks(t.tx, project, custom, ops, author, t.s.Stamp())
}

// State — задача глазами правок.
func (t *Task) State() *issue.State {
	return &issue.State{
		ID: t.ID, Key: t.Key, Type: t.Type, Title: t.Title, Description: t.Description,
		Status: t.Status, StatusLabel: t.StatusLabel, Category: t.Category, Project: t.Project,
		Priority: t.Priority, Assignee: t.Assignee, Refs: t.Refs, Due: t.Due, Start: t.Start,
		Points: t.Points, Hours: t.Hours, Value: t.Value, Seq: t.Seq,
		FixVersionID: t.FixVersionID, FixVersion: t.FixVersion,
		SprintID: t.SprintID, SprintName: t.SprintName, SprintState: t.SprintState,
		ExplicitMin: t.ExplicitMin, WorkflowID: t.WorkflowID, ProjectArchived: t.ProjectArchived,
		Custom: t.Custom, DoneAt: t.DoneAt, UpdatedAt: t.UpdatedAt, Rank: t.Rank,
	}
}

// Placed — статус и спринт задачи для правила «спринт ⇔ статус».
func (t *Task) Placed() issue.Placed {
	return issue.Placed{Status: t.Status, StatusLabel: t.StatusLabel, Category: t.Category, SprintState: t.SprintState, Handle: t.Handle()}
}
