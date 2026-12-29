package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
)

type gitRepo struct{ q Querier }

type gitTx struct {
	gitRepo
	taskRepo
	tx *sql.Tx
}

var (
	_ issue.GitReads = gitRepo{}
	_ issue.GitTx    = gitTx{}
)

func (s *Store) GitRepo() issue.GitReads { return gitRepo{s.DB} }

const gitRepoCols = `id, project, name, host, prefix, created_at, last_at, committed_at`

func scanGitRepo(r rowScanner, extra ...any) (*issue.GitRepo, error) {
	g := &issue.GitRepo{}
	var last, committed sql.NullString
	err := r.Scan(append([]any{&g.ID, &g.Project, &g.Name, &g.Host, &g.Prefix, &g.CreatedAt, &last, &committed}, extra...)...)
	g.LastAt, g.CommittedAt = last.String, committed.String
	return g, err
}

func (r gitRepo) GitRepoByPrefix(ctx context.Context, prefix string) (*issue.GitRepo, string, bool, error) {
	var hash string
	g, err := scanGitRepo(r.q.QueryRowContext(ctx, `SELECT `+gitRepoCols+`, hash FROM git_repos WHERE prefix = ?`, prefix), &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	return g, hash, err == nil, err
}

func (r gitRepo) GitRepoByID(ctx context.Context, id int64) (*issue.GitRepo, bool, error) {
	g, err := scanGitRepo(r.q.QueryRowContext(ctx, `SELECT `+gitRepoCols+` FROM git_repos WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return g, err == nil, err
}

func (r gitRepo) GitRepos(ctx context.Context, project string) ([]*issue.GitRepo, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+gitRepoCols+` FROM git_repos WHERE project = ? ORDER BY id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.GitRepo
	for rows.Next() {
		g, err := scanGitRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r gitRepo) GitConnected(ctx context.Context, project string) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM git_repos WHERE project = ? AND name <> ''`, project).Scan(&n)
	return n > 0, err
}

func (r gitRepo) TaskGit(ctx context.Context, task int64, project string) ([]*issue.GitBranchRow, []*issue.GitCommitRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT g.name, g.last_at, b.branch FROM git_branches b JOIN git_repos g ON g.id = b.repo_id
		WHERE b.task_id = ? AND g.project = ? ORDER BY g.name, b.updated_at DESC, b.branch`, task, project)
	if err != nil {
		return nil, nil, err
	}
	var branches []*issue.GitBranchRow
	for rows.Next() {
		b := &issue.GitBranchRow{}
		var last sql.NullString
		if err := rows.Scan(&b.RepoName, &last, &b.Branch); err != nil {
			rows.Close()
			return nil, nil, err
		}
		b.RepoLast = last.String
		branches = append(branches, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err = r.q.QueryContext(ctx, `SELECT g.name, c.sha, c.branch, c.title, c.author, c.committed_at FROM git_commits c
		JOIN git_repos g ON g.id = c.repo_id WHERE c.task_id = ? AND g.project = ? ORDER BY c.committed_at DESC, c.sha`, task, project)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var commits []*issue.GitCommitRow
	for rows.Next() {
		c := &issue.GitCommitRow{}
		if err := rows.Scan(&c.RepoName, &c.SHA, &c.Branch, &c.Title, &c.Author, &c.At); err != nil {
			return nil, nil, err
		}
		commits = append(commits, c)
	}
	return branches, commits, rows.Err()
}

func (r gitTx) AddGitRepo(ctx context.Context, g *issue.GitRepo, hash string) (int64, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO git_repos(project, name, host, prefix, hash, created_at) VALUES (?, '', '', ?, ?, ?) RETURNING id`,
		g.Project, g.Prefix, hash, g.CreatedAt).Scan(&id)
	return id, err
}

func (r gitTx) RemoveGitRepo(ctx context.Context, project string, id int64) (string, bool, error) {
	var name string
	err := r.tx.QueryRowContext(ctx, `DELETE FROM git_repos WHERE id = ? AND project = ? RETURNING name`, id, project).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

func (r gitTx) TouchGitRepo(ctx context.Context, id int64, name, host, at string, committed bool) error {
	if _, err := r.tx.ExecContext(ctx, `UPDATE git_repos SET name = ?, host = ?, last_at = ? WHERE id = ?`, name, host, at, id); err != nil || !committed {
		return err
	}
	_, err := r.tx.ExecContext(ctx, `UPDATE git_repos SET committed_at = ? WHERE id = ?`, at, id)
	return err
}

func (r gitTx) AddGitBranch(ctx context.Context, repo, task int64, branch, at string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_branches(repo_id, task_id, branch, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (repo_id, task_id, branch) DO UPDATE SET updated_at = excluded.updated_at`, repo, task, branch, at)
	return err
}

func (r gitTx) AddGitCommit(ctx context.Context, repo, task int64, c issue.GitCommit) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_commits(repo_id, task_id, sha, branch, title, author, committed_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (repo_id, task_id, sha) DO NOTHING`, repo, task, c.SHA, c.Branch, c.Title, c.Author, c.At)
	return err
}

func (r gitTx) RemoveGitCommits(ctx context.Context, repo int64, branch string, shas []string) error {
	for _, sha := range shas {
		if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_commits WHERE repo_id = ? AND branch = ? AND sha = ?`, repo, branch, sha); err != nil {
			return err
		}
	}
	return nil
}

func (r gitTx) DropGitBranch(ctx context.Context, repo int64, branch string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_branches WHERE repo_id = ? AND branch = ? AND NOT EXISTS
		(SELECT 1 FROM git_commits c WHERE c.repo_id = git_branches.repo_id AND c.task_id = git_branches.task_id AND c.branch = git_branches.branch)`, repo, branch)
	return err
}

func (r gitTx) TrimGit(ctx context.Context, repo, task int64, commits, branches int) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_commits WHERE repo_id = ? AND task_id = ? AND sha NOT IN
		(SELECT sha FROM git_commits WHERE repo_id = ? AND task_id = ? ORDER BY committed_at DESC, sha LIMIT ?)`, repo, task, repo, task, commits); err != nil {
		return err
	}
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_branches WHERE repo_id = ? AND task_id = ? AND branch NOT IN
		(SELECT branch FROM git_branches WHERE repo_id = ? AND task_id = ? ORDER BY updated_at DESC, branch LIMIT ?)`, repo, task, repo, task, branches)
	return err
}

// Branches and commits go by cascade.
func (r gitTx) DropProjectGit(ctx context.Context, project string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_repos WHERE project = ?`, project)
	return err
}

const gitBranchFrom = `git_branches gb JOIN git_repos gr ON gr.id = gb.repo_id`

// GitBranchSQL opens "the task has a branch" (a link exists only through a repository of the task's own project);
// append conditions on gb.branch and close the parenthesis.
const GitBranchSQL = `EXISTS (SELECT 1 FROM ` + gitBranchFrom + ` WHERE gb.task_id = t.id AND gr.project = t.project`

func markBranches(ctx context.Context, q Querier, byID map[int64]*Task) error {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT gb.task_id, gr.project FROM `+gitBranchFrom)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var project string
		if err := rows.Scan(&id, &project); err != nil {
			return err
		}
		if t := byID[id]; t != nil && t.Project == project {
			t.HasBranch = true
		}
	}
	return rows.Err()
}
