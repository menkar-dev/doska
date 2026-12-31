package store

import (
	"context"
	"database/sql"
	"slices"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

type importReads struct {
	s *Store
	q Querier
}

type importTx struct {
	importReads
	tx *sql.Tx
}

var _ issue.ImportTx = importTx{}

func (s *Store) ImportReads() issue.ImportReads { return importReads{s, s.DB} }

func (r importReads) Types(ctx context.Context) (issue.Types, error) { return ReadTypes(ctx, r.q) }

func (r importReads) ProjectTypes(ctx context.Context, project string) (issue.ProjectTypes, error) {
	return readProjectTypes(ctx, r.q, project)
}

func (r importReads) projects() projectRepo { return projectRepo{q: r.q} }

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

func (r importReads) Stamp() string { return r.s.Stamp() }

func (r importReads) TakenNumbers(ctx context.Context, project, prefix string) (map[int64]bool, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT seq FROM tasks WHERE project = ? AND seq IS NOT NULL
		UNION SELECT CAST(substr(key, ?) AS INTEGER) FROM task_keys WHERE key LIKE ?`, project, len(prefix)+2, prefix+"-%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

func (r importReads) Users(ctx context.Context) ([]*issue.User, error) {
	return userRepo{r.q}.Users(ctx)
}

func (r importReads) LabelNames(ctx context.Context) ([]issue.Label, error) {
	return labelRepo{r.q}.LabelNames(ctx)
}

func (r importReads) Imported(ctx context.Context, project string) ([]issue.ImportedRec, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT i.orig_key, i.orig_id, i.source, i.task_id, t.type, t.project, COALESCE(t.seq, 0)
		FROM task_imports i JOIN tasks t ON t.id = i.task_id WHERE i.project = ? OR t.project = ?
		ORDER BY CASE WHEN t.project = ? THEN 1 ELSE 0 END, i.task_id`, project, project, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.ImportedRec
	for rows.Next() {
		var x issue.ImportedRec
		if err := rows.Scan(&x.Key, &x.ID, &x.Source, &x.Task, &x.Type, &x.Project, &x.Seq); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (r importReads) ImportVersions(ctx context.Context, project string) ([]issue.ImportVersion, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT id, name, status FROM versions WHERE project = ? ORDER BY id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.ImportVersion
	for rows.Next() {
		var v issue.ImportVersion
		var status string
		if err := rows.Scan(&v.ID, &v.Name, &status); err != nil {
			return nil, err
		}
		v.Released = status == "released"
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r importReads) BlockEdges(ctx context.Context) ([]issue.ImportBlock, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT src, dst FROM task_links WHERE kind = '`+linkBlocks+`' ORDER BY src, dst`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.ImportBlock
	for rows.Next() {
		var e issue.ImportBlock
		if err := rows.Scan(&e.Src, &e.Dst); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (t importTx) tasks() taskTx { return t.s.taskTx(t.tx, t.tx) }

func (t importTx) NextRank(ctx context.Context) (string, error) { return t.tasks().NextRank(ctx) }

func (t importTx) InsertImported(ctx context.Context, author string, rows []issue.ImportRow) ([]int64, error) {
	return t.tasks().InsertImported(ctx, author, rows)
}

func (t importTx) AddImportedTags(ctx context.Context, tags []issue.ImportTag) error {
	return t.tasks().AddImportedTags(ctx, tags)
}

func (t importTx) AppendImported(ctx context.Context, author string, events []issue.ImportEvent) error {
	return t.s.entryTx(t.tx).AppendImported(ctx, author, events)
}

func (t importTx) AppendImportedQuiet(ctx context.Context, author string, events []issue.ImportEvent) error {
	ids, err := t.s.entryTx(t.tx).AppendReturning(ctx, author, events)
	if err != nil {
		return err
	}
	return t.s.notificationTx(t.tx).DropEntries(ctx, ids)
}

func (t importTx) TaskLabel(ctx context.Context, id int64) string {
	return t.tasks().TaskLabel(ctx, id)
}

func (t importTx) AppendImportedComments(ctx context.Context, author string, comments []issue.ImportEntry) error {
	return t.s.entryTx(t.tx).AppendImportedComments(ctx, author, comments)
}

func (t importTx) SetImportedAssignee(ctx context.Context, who string, ids []int64) error {
	return t.tasks().SetImportedAssignee(ctx, who, ids)
}

func (t importTx) RememberKeys(ctx context.Context, keys []issue.KeyAlias) error {
	return t.tasks().RememberKeys(ctx, keys)
}

func (t importTx) Rebalance(ctx context.Context) error { return t.tasks().Rebalance(ctx) }

func (t importTx) RemoveImportWatchers(ctx context.Context, ids []int64) error {
	return t.s.notificationTx(t.tx).RemoveImportWatchers(ctx, ids)
}

func (t importTx) InsertImportedLinks(ctx context.Context, links []issue.ImportLink) error {
	return linkTx{linkRepo{t.tx, nil}, t.tx, t.s.Stamp}.InsertImportedLinks(ctx, links)
}

func (t importTx) SetNextNumber(ctx context.Context, project string, n int64) error {
	return projectTx{t.projects(), t.tx, t.s.Stamp}.SetNextNumber(ctx, project, n)
}

func (t importTx) RecordImports(ctx context.Context, recs []issue.ImportRecord) error {
	at := t.s.Stamp()
	for part := range slices.Chunk(recs, batchRows) {
		args := make([]any, 0, len(part)*7)
		for _, r := range part {
			args = append(args, r.Task, r.Project, r.Source, r.Key, r.ID, at, r.Hashes)
		}
		// #nosec G202 -- only placeholders, by the number of rows
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO task_imports(task_id, project, source, orig_key, orig_id, imported_at, hashes)
			VALUES `+valuesRows(len(part), 7), args...); err != nil {
			return err
		}
	}
	return nil
}
