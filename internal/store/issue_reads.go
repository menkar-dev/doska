package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Чтения, на которых сценарии создания и правки принимают решения; сами решения — в internal/issue.

// Правила записи в проект, выбора версии и меток — в internal/issue; порт сценариев создания и правки
// сводит их с чтениями этой единицы работы.
func (t issueTx) Workflow(ctx context.Context, id int64) (*workflow.Workflow, bool, error) {
	return workflowRepo{q: t.tx}.Workflow(ctx, id)
}

func (t issueTx) DefaultWorkflowID(ctx context.Context) (int64, error) {
	return workflowRepo{q: t.tx}.DefaultWorkflowID(ctx)
}

func (t issueTx) ProjectWorkflowID(ctx context.Context, project string) (int64, bool, error) {
	return workflowRepo{q: t.tx}.ProjectWorkflowID(ctx, project)
}

func (t issueTx) DefaultChildType(ctx context.Context, parent int64) (string, error) {
	return defaultChildType(ctx, t.tx, parent)
}

func (t issueTx) NextSeq(ctx context.Context, project string) (*int64, error) {
	return nextSeq(ctx, t.tx, project)
}

func (t issueTx) Author(a string) string { return authorOr(a) }

func (t issueTx) Stamp() string { return t.s.Stamp() }

// Current — задача, какой её видит правка.
func (t issueTx) Current(ctx context.Context, id int64) (*issue.State, error) {
	cur, err := getTx(ctx, t.tx, id)
	if err != nil {
		return nil, err
	}
	return cur.State(), nil
}

// Snapshot — задача «до» с вычисляемыми полями, для ответа адаптера.
func (t issueTx) Snapshot(ctx context.Context, id int64) (any, error) {
	b, err := getTx(ctx, t.tx, id)
	if err == nil {
		err = t.s.taskRepo().decorateIn(ctx, t.tx, []*Task{b})
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

// LastAuthor — автор последней записи журнала задачи; пусто, если её нет.
func (t issueTx) LastAuthor(ctx context.Context, id int64) string {
	var who string
	t.tx.QueryRowContext(ctx, `SELECT author FROM entries WHERE task_id = ? ORDER BY id DESC LIMIT 1`, id).Scan(&who)
	return who
}

func (t issueTx) Tags(ctx context.Context, id int64) ([]string, error) { return tagsTx(ctx, t.tx, id) }

// KeyOf — ключ задачи в проекте по номеру: префикс проекта и номер.
func (t issueTx) KeyOf(ctx context.Context, project string, seq *int64) (string, error) {
	var prefix string
	if project != "" {
		if err := t.tx.QueryRowContext(ctx, `SELECT COALESCE(prefix, '') FROM projects WHERE key = ?`, project).Scan(&prefix); err != nil {
			return "", err
		}
	}
	return taskKey(prefix, seq), nil
}

// VersionName — имя версии для журнала; «—», если версии не прочитать.
func (t issueTx) VersionName(ctx context.Context, id int64) string {
	return versionRepo{q: t.tx}.versionName(ctx, id)
}

func (t issueTx) SprintName(ctx context.Context, id int64) string {
	var n string
	t.tx.QueryRowContext(ctx, `SELECT name FROM sprints WHERE id = ?`, id).Scan(&n)
	return n
}

// ParentOf — родитель по связи subtask_of; 0, если его нет.
func (t issueTx) ParentOf(ctx context.Context, id int64) (int64, error) {
	var parent int64
	err := t.tx.QueryRowContext(ctx, `SELECT src FROM task_links WHERE kind = 'parent' AND dst = ?`, id).Scan(&parent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return parent, nil
}
