package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Репозиторий импорта: пишет task_imports, остальные записи — репозиториями своих таблиц.

type importReads struct {
	s *Store
	q Querier
}

type importTx struct {
	importReads
	tx *sql.Tx
}

var _ issue.ImportTx = importTx{}

// ImportReads — чтения предпросмотра вне единицы работы.
func (s *Store) ImportReads() issue.ImportReads { return importReads{s, s.DB} }

func (r importReads) projects() projectRepo { return projectRepo{q: r.q, d: r.s.Dialect} }

func (r importReads) Workflow(ctx context.Context, id int64) (*workflow.Workflow, bool, error) {
	return workflowRepo{q: r.q}.Workflow(ctx, id)
}

func (r importReads) DefaultWorkflowID(ctx context.Context) (int64, error) {
	return workflowRepo{q: r.q}.DefaultWorkflowID(ctx)
}

func (r importReads) ProjectWorkflowID(ctx context.Context, project string) (int64, bool, error) {
	return workflowRepo{q: r.q}.ProjectWorkflowID(ctx, project)
}

func (r importReads) ProjectDetail(ctx context.Context, key string) (issue.ProjectDetail, bool, error) {
	return r.projects().ProjectDetail(ctx, key)
}

func (r importReads) UsedPrefixes(ctx context.Context, key string) ([]string, []string, error) {
	return r.projects().UsedPrefixes(ctx, key)
}

func (r importReads) PrefixOwner(ctx context.Context, prefix, except string) (string, bool) {
	return r.projects().PrefixOwner(ctx, prefix, except)
}

func (r importReads) NextNumber(ctx context.Context, project string) (n int64, err error) {
	err = r.q.QueryRowContext(ctx, `SELECT next_seq FROM projects WHERE key = ?`, project).Scan(&n)
	return n, err
}

func (r importReads) Users(ctx context.Context) ([]*issue.User, error) {
	return userRepo{r.q}.Users(ctx)
}

func (r importReads) LabelNames(ctx context.Context) ([]issue.Label, error) {
	return labelRepo{r.q}.LabelNames(ctx)
}

func (r importReads) Imported(ctx context.Context, project, source string) ([]issue.ImportedRec, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT i.orig_key, i.orig_id, i.task_id, t.type
		FROM task_imports i JOIN tasks t ON t.id = i.task_id WHERE i.project = ? AND i.source = ? ORDER BY i.task_id`, project, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.ImportedRec
	for rows.Next() {
		var x issue.ImportedRec
		if err := rows.Scan(&x.Key, &x.ID, &x.Task, &x.Type); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (t importTx) tasks() taskTx { return t.s.taskTx(t.tx, t.tx) }

func (t importTx) NextRank(ctx context.Context) (string, error) { return t.tasks().NextRank(ctx) }

func (t importTx) InsertImported(ctx context.Context, r issue.ImportRow) (int64, error) {
	return t.tasks().InsertImported(ctx, r)
}

func (t importTx) AddTags(ctx context.Context, id int64, tags []string) error {
	return t.tasks().AddTags(ctx, id, tags)
}

func (t importTx) SetImportedAssignee(ctx context.Context, id int64, who string) error {
	return t.tasks().SetImportedAssignee(ctx, id, who)
}

func (t importTx) RememberKey(ctx context.Context, key string, id int64) error {
	return t.tasks().RememberKey(ctx, key, id)
}

func (t importTx) Rebalance(ctx context.Context) error { return t.tasks().Rebalance(ctx) }

func (t importTx) RemoveWatchers(ctx context.Context, id int64) error {
	return t.s.notificationTx(t.tx).RemoveWatchers(ctx, id)
}

func (t importTx) InsertLink(ctx context.Context, kind string, src, dst int64) error {
	return linkTx{linkRepo{t.tx}, t.tx, t.s.Stamp}.InsertLink(ctx, kind, src, dst)
}

func (t importTx) SetNextNumber(ctx context.Context, project string, n int64) error {
	return projectTx{t.projects(), t.tx, t.s.Stamp}.SetNextNumber(ctx, project, n)
}

func (t importTx) RecordImport(ctx context.Context, r issue.ImportRecord) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO task_imports(task_id, project, source, orig_key, orig_id, imported_at, hashes)
		VALUES (?,?,?,?,?,?,?)`, r.Task, r.Project, r.Source, r.Key, r.ID, t.s.Stamp(), r.Hashes)
	return err
}
