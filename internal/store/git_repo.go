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

func (r gitRepo) TaskPulls(ctx context.Context, task int64, project string) ([]*issue.GitPullRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT g.name, m.github, p.number, p.title, p.state, p.tests, p.branch, p.head FROM git_pull_links l
		JOIN git_pulls p ON p.repo_id = l.repo_id AND p.number = l.number JOIN git_repos g ON g.id = p.repo_id
		JOIN git_remotes m ON m.repo_id = g.id WHERE l.task_id = ? AND g.project = ? ORDER BY g.name, p.number DESC`, task, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.GitPullRow
	for rows.Next() {
		p := &issue.GitPullRow{}
		if err := rows.Scan(&p.RepoName, &p.GitHub, &p.Number, &p.Title, &p.State, &p.Tests, &p.Branch, &p.Head); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const gitHubCols = `project, token, checked_at, error`

func scanGitHub(r rowScanner) (*issue.GitHubSetting, error) {
	s := &issue.GitHubSetting{}
	var checked sql.NullString
	err := r.Scan(&s.Project, &s.Token, &checked, &s.Error)
	s.CheckedAt = checked.String
	return s, err
}

func (r gitRepo) GitHubSetting(ctx context.Context, project string) (*issue.GitHubSetting, bool, error) {
	s, err := scanGitHub(r.q.QueryRowContext(ctx, `SELECT `+gitHubCols+` FROM git_github WHERE project = ?`, project))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return s, err == nil, err
}

func (r gitRepo) GitHubSettings(ctx context.Context) ([]*issue.GitHubSetting, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+gitHubCols+` FROM git_github ORDER BY project`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.GitHubSetting
	for rows.Next() {
		s, err := scanGitHub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r gitRepo) GitRemotes(ctx context.Context, project string) ([]issue.GitRemoteRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT m.repo_id, m.github FROM git_remotes m JOIN git_repos g ON g.id = m.repo_id
		WHERE g.project = ? ORDER BY m.repo_id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.GitRemoteRow
	for rows.Next() {
		var m issue.GitRemoteRow
		if err := rows.Scan(&m.RepoID, &m.GitHub); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r gitTx) SetGitRemote(ctx context.Context, repo int64, github string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_remotes(repo_id, github) VALUES (?, ?) ON CONFLICT (repo_id) DO NOTHING`, repo, github)
	return err
}

func (r gitTx) SaveGitHub(ctx context.Context, project, token string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_github(project, token) VALUES (?, ?)
		ON CONFLICT (project) DO UPDATE SET token = excluded.token, error = ''`, project, token)
	return err
}

const gitPullsOfProject = `DELETE FROM git_pulls WHERE repo_id IN (SELECT id FROM git_repos WHERE project = ?)`

func (r gitTx) DropGitHub(ctx context.Context, project string) error {
	if _, err := r.tx.ExecContext(ctx, gitPullsOfProject, project); err != nil {
		return err
	}
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_github WHERE project = ?`, project)
	return err
}

func (r gitTx) SetGitHubResult(ctx context.Context, project, checked, code string) error {
	if checked == "" {
		_, err := r.tx.ExecContext(ctx, `UPDATE git_github SET error = ? WHERE project = ?`, code, project)
		return err
	}
	_, err := r.tx.ExecContext(ctx, `UPDATE git_github SET checked_at = ?, error = ? WHERE project = ?`, checked, code, project)
	return err
}

func (r gitTx) SaveGitPull(ctx context.Context, repo int64, p issue.GitPull, tasks []int64) (string, error) {
	var tests string
	err := r.tx.QueryRowContext(ctx, `INSERT INTO git_pulls(repo_id, number, title, state, tests, branch, head) VALUES (?, ?, ?, ?, '', ?, ?)
		ON CONFLICT (repo_id, number) DO UPDATE SET title = excluded.title, state = excluded.state, branch = excluded.branch,
		tests = CASE WHEN git_pulls.head = excluded.head THEN git_pulls.tests ELSE '' END, head = excluded.head RETURNING tests`,
		repo, p.Number, p.Title, p.State, p.Branch, p.Head).Scan(&tests)
	if err != nil {
		return "", err
	}
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_pull_links WHERE repo_id = ? AND number = ?`, repo, p.Number); err != nil {
		return "", err
	}
	for _, task := range tasks {
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO git_pull_links(repo_id, number, task_id) VALUES (?, ?, ?)`, repo, p.Number, task); err != nil {
			return "", err
		}
	}
	return tests, nil
}

func (r gitTx) DropGitPull(ctx context.Context, repo int64, number int) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_pulls WHERE repo_id = ? AND number = ?`, repo, number)
	return err
}

func (r gitTx) SetGitTests(ctx context.Context, repo int64, number int, head, tests string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE git_pulls SET tests = ? WHERE repo_id = ? AND number = ? AND head = ?`, tests, repo, number, head)
	return err
}

// Branches and commits go by cascade.
func (r gitTx) DropProjectGit(ctx context.Context, project string) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_github WHERE project = ?`, project); err != nil {
		return err
	}
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_repos WHERE project = ?`, project)
	return err
}

const gitBranchFrom = `git_branches gb JOIN git_repos gr ON gr.id = gb.repo_id`

// GitBranchSQL opens "the task has a branch" (a link exists only through a repository of the task's own project);
// append conditions on gb.branch and close the parenthesis.
const GitBranchSQL = `EXISTS (SELECT 1 FROM ` + gitBranchFrom + ` WHERE gb.task_id = t.id AND gr.project = t.project`

const gitPullFrom = `git_pull_links pl JOIN git_pulls p ON p.repo_id = pl.repo_id AND p.number = pl.number
	JOIN git_repos gr ON gr.id = p.repo_id`

// GitPullSQL opens "the task has a pull request"; append conditions on p.state and close the parenthesis.
const GitPullSQL = `EXISTS (SELECT 1 FROM ` + gitPullFrom + ` WHERE pl.task_id = t.id AND gr.project = t.project`

// the board shows one mark: an open pull request beats a merged one, a merged one a closed one, failed tests beat the rest
var pullRank = map[string]int{"closed": 1, "merged": 2, "open": 3, "passed": 4, "running": 5, "failed": 6}

func markPulls(ctx context.Context, q Querier, byID map[int64]*Task) error {
	rows, err := q.QueryContext(ctx, `SELECT pl.task_id, gr.project, p.state, p.tests FROM `+gitPullFrom)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var project, state, tests string
		if err := rows.Scan(&id, &project, &state, &tests); err != nil {
			return err
		}
		if state == "open" && tests != "" {
			state = tests
		}
		if t := byID[id]; t != nil && t.Project == project && pullRank[state] > pullRank[t.PullState] {
			t.PullState = state
		}
	}
	return rows.Err()
}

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
