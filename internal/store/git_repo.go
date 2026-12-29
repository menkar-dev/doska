package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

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

const gitRepoCols = `id, project, name, host, COALESCE(prefix, ''), created_at, last_at, committed_at`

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

func (r gitRepo) GitConnected(ctx context.Context, project string) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM git_repos WHERE project = ? AND name <> ''`, project).Scan(&n)
	return n > 0, err
}

func (r gitRepo) TaskGit(ctx context.Context, task int64, project string) ([]*issue.GitBranchRow, []*issue.GitCommitRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT g.id, b.branch, b.commits_total FROM git_branches b JOIN git_repos g ON g.id = b.repo_id
		WHERE b.task_id = ? AND g.project = ? ORDER BY g.name, b.updated_at DESC, b.branch`, task, project)
	if err != nil {
		return nil, nil, err
	}
	var branches []*issue.GitBranchRow
	for rows.Next() {
		b := &issue.GitBranchRow{}
		if err := rows.Scan(&b.Repo, &b.Branch, &b.Total); err != nil {
			rows.Close()
			return nil, nil, err
		}
		branches = append(branches, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err = r.q.QueryContext(ctx, `SELECT g.id, c.sha, c.branch, c.title, c.author, c.committed_at FROM git_commits c
		JOIN git_repos g ON g.id = c.repo_id WHERE c.task_id = ? AND g.project = ? ORDER BY c.committed_at DESC, c.sha`, task, project)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var commits []*issue.GitCommitRow
	for rows.Next() {
		c := &issue.GitCommitRow{}
		if err := rows.Scan(&c.Repo, &c.SHA, &c.Branch, &c.Title, &c.Author, &c.At); err != nil {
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

func (r gitTx) AddGitServerRepo(ctx context.Context, project, name, at string) (int64, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO git_repos(project, name, host, created_at) VALUES (?, ?, '', ?) RETURNING id`,
		project, name, at).Scan(&id)
	return id, err
}

func (r gitTx) AddGitBranch(ctx context.Context, repo, task int64, branch, at string, server bool, total int) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_branches(repo_id, task_id, branch, updated_at, from_server, commits_total) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (repo_id, task_id, branch) DO UPDATE SET updated_at = excluded.updated_at,
		from_server = git_branches.from_server OR excluded.from_server,
		commits_total = CASE WHEN excluded.commits_total > 0 THEN excluded.commits_total ELSE git_branches.commits_total END`,
		repo, task, branch, at, server, total)
	return err
}

func (r gitTx) AddGitCommit(ctx context.Context, repo, task int64, c issue.GitCommit, server bool) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_commits(repo_id, task_id, sha, branch, title, author, committed_at, from_server) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (repo_id, task_id, sha) DO UPDATE SET from_server = git_commits.from_server OR excluded.from_server`,
		repo, task, c.SHA, c.Branch, c.Title, c.Author, c.At, server)
	return err
}

// the names and ids are passed as one JSON value: their number is not bounded by the parameters of a query
func gitList(v []string) string {
	if v == nil {
		v = []string{}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (r gitTx) KeepGitServerCommits(ctx context.Context, repo int64, branch string, shas []string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_commits WHERE repo_id = ? AND branch = ? AND from_server
		AND sha NOT IN (SELECT json_array_elements_text(?::json))`, repo, branch, gitList(shas))
	return err
}

// MoveGitCommits gives a branch the commits listed under a name the server had and has no more.
func (r gitTx) MoveGitCommits(ctx context.Context, repo int64, branch string, shas, listed []string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE git_commits c SET branch = ? WHERE c.repo_id = ? AND c.from_server
		AND c.sha IN (SELECT json_array_elements_text(?::json)) AND c.branch NOT IN (SELECT json_array_elements_text(?::json))
		AND EXISTS (SELECT 1 FROM git_branches o WHERE o.repo_id = c.repo_id AND o.task_id = c.task_id AND o.branch = c.branch AND o.from_server)
		AND EXISTS (SELECT 1 FROM git_branches n WHERE n.repo_id = c.repo_id AND n.task_id = c.task_id AND n.branch = ?)`,
		branch, repo, gitList(shas), gitList(listed), branch)
	return err
}

func (r gitTx) KeepGitServerBranches(ctx context.Context, repo int64, branches []string) error {
	list := gitList(branches)
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_heads WHERE repo_id = ? AND branch NOT IN (SELECT json_array_elements_text(?::json))`,
		repo, list); err != nil {
		return err
	}
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_branches WHERE repo_id = ? AND from_server AND branch NOT IN (SELECT json_array_elements_text(?::json))
		AND NOT EXISTS (SELECT 1 FROM git_commits c WHERE c.repo_id = git_branches.repo_id AND c.task_id = git_branches.task_id AND c.branch = git_branches.branch)`,
		repo, list)
	return err
}

func (r gitTx) SetGitHead(ctx context.Context, repo int64, branch, head string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_heads(repo_id, branch, head) VALUES (?, ?, ?)
		ON CONFLICT (repo_id, branch) DO UPDATE SET head = excluded.head`, repo, branch, head)
	return err
}

func (r gitRepo) GitHeads(ctx context.Context, repo int64) (map[string]string, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT branch, head FROM git_heads WHERE repo_id = ?`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var branch, head string
		if err := rows.Scan(&branch, &head); err != nil {
			return nil, err
		}
		out[branch] = head
	}
	return out, rows.Err()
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

// permissions are short words of the connector contract, never with a comma
func splitMissing(v string) []string {
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

func (r gitRepo) TaskPulls(ctx context.Context, task int64, project string) ([]*issue.GitPullRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT g.id, m.server, m.path, m.checked_at, m.error, m.missing, p.number, p.title, p.state, p.tests, p.branch, p.head
		FROM git_pull_links l JOIN git_pulls p ON p.repo_id = l.repo_id AND p.number = l.number JOIN git_repos g ON g.id = p.repo_id
		JOIN git_remotes m ON m.repo_id = g.id WHERE l.task_id = ? AND g.project = ? ORDER BY g.name, p.number DESC`, task, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.GitPullRow
	for rows.Next() {
		p := &issue.GitPullRow{}
		var checked sql.NullString
		var missing string
		if err := rows.Scan(&p.Repo, &p.Server, &p.Path, &checked, &p.Error, &missing, &p.Number, &p.Title, &p.State, &p.Tests, &p.Branch, &p.Head); err != nil {
			return nil, err
		}
		p.CheckedAt, p.Missing = checked.String, splitMissing(missing)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r gitRepo) GitRemotes(ctx context.Context, project string) ([]issue.GitRemoteRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT g.id, g.name, g.host, g.prefix IS NOT NULL, g.created_at, g.last_at, g.committed_at,
		COALESCE(m.server, 'github'), m.suggested, m.path, m.checked_at, m.error, m.missing
		FROM git_repos g LEFT JOIN git_remotes m ON m.repo_id = g.id WHERE g.project = ? ORDER BY g.id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.GitRemoteRow
	for rows.Next() {
		var m issue.GitRemoteRow
		var last, committed, suggested, path, checked, code, missing sql.NullString
		if err := rows.Scan(&m.RepoID, &m.Name, &m.Host, &m.Hook, &m.CreatedAt, &last, &committed, &m.Server, &suggested, &path,
			&checked, &code, &missing); err != nil {
			return nil, err
		}
		m.LastAt, m.CommittedAt, m.Suggested, m.Path = last.String, committed.String, suggested.String, path.String
		m.CheckedAt, m.Error, m.Missing = checked.String, code.String, splitMissing(missing.String)
		out = append(out, m)
	}
	return out, rows.Err()
}

func scanStrings(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r gitRepo) GitRemoteProjects(ctx context.Context, server string) ([]string, error) {
	return scanStrings(r.q.QueryContext(ctx, `SELECT DISTINCT g.project FROM git_repos g JOIN git_remotes m ON m.repo_id = g.id
		WHERE m.server = ? AND m.path <> '' ORDER BY g.project`, server))
}

func (r gitRepo) GitServerToken(ctx context.Context, server string) (*issue.GitServerToken, bool, error) {
	t := &issue.GitServerToken{Server: server}
	var expires sql.NullString
	err := r.q.QueryRowContext(ctx, `SELECT token, state, expires FROM git_server_tokens WHERE server = ?`, server).Scan(&t.Token, &t.State, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	t.Expires = expires.String
	return t, err == nil, err
}

func (r gitRepo) GitProjectToken(ctx context.Context, project, server string) (string, bool, error) {
	var sealed string
	err := r.q.QueryRowContext(ctx, `SELECT token FROM git_project_tokens WHERE project = ? AND server = ?`, project, server).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return sealed, err == nil, err
}

func (r gitRepo) GitProjectTokens(ctx context.Context, server string) ([]string, error) {
	return scanStrings(r.q.QueryContext(ctx, `SELECT project FROM git_project_tokens WHERE server = ? ORDER BY project`, server))
}

func scanNumbers(rows *sql.Rows, err error) ([]int, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r gitRepo) GitOpenPulls(ctx context.Context, repo int64) ([]int, error) {
	return scanNumbers(r.q.QueryContext(ctx, `SELECT number FROM git_pulls WHERE repo_id = ? AND state = 'open' ORDER BY number`, repo))
}

func (r gitTx) SuggestGitRemote(ctx context.Context, repo int64, server, path string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_remotes(repo_id, server, suggested) VALUES (?, ?, ?)
		ON CONFLICT (repo_id) DO UPDATE SET suggested = excluded.suggested,
		server = CASE WHEN git_remotes.path = '' THEN excluded.server ELSE git_remotes.server END`, repo, server, path)
	return err
}

func (r gitTx) SetGitRemote(ctx context.Context, project string, repo int64, server, path string) (bool, error) {
	var was sql.NullString
	err := r.tx.QueryRowContext(ctx, `SELECT m.path FROM git_repos g LEFT JOIN git_remotes m ON m.repo_id = g.id
		WHERE g.id = ? AND g.project = ?`, repo, project).Scan(&was)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || was.String == path {
		return err == nil, err
	}
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_pulls WHERE repo_id = ?`, repo); err != nil {
		return false, err
	}
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_heads WHERE repo_id = ?`, repo); err != nil {
		return false, err
	}
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_commits WHERE repo_id = ? AND from_server`, repo); err != nil {
		return false, err
	}
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_branches WHERE repo_id = ? AND from_server`, repo); err != nil {
		return false, err
	}
	_, err = r.tx.ExecContext(ctx, `INSERT INTO git_remotes(repo_id, server, path) VALUES (?, ?, ?)
		ON CONFLICT (repo_id) DO UPDATE SET server = excluded.server, path = excluded.path, checked_at = NULL, error = '', missing = ''`,
		repo, server, path)
	return true, err
}

func (r gitTx) GitRemoteIs(ctx context.Context, project string, repo int64, server, path string) (bool, error) {
	var n int
	err := r.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM git_remotes m JOIN git_repos g ON g.id = m.repo_id
		WHERE g.project = ? AND g.id = ? AND m.server = ? AND m.path = ?`, project, repo, server, path).Scan(&n)
	return n > 0, err
}

func (r gitTx) SaveGitServerToken(ctx context.Context, server, sealed, expires string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO git_server_tokens(server, token, expires) VALUES (?, ?, NULLIF(?, '')::timestamptz)
		ON CONFLICT (server) DO UPDATE SET token = excluded.token, expires = excluded.expires, state = ''`, server, sealed, expires)
	return err
}

func (r gitTx) SetGitServerState(ctx context.Context, server, sealed, state, expires string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE git_server_tokens SET state = ?, expires = COALESCE(NULLIF(?, '')::timestamptz, expires)
		WHERE server = ? AND token = ?`, state, expires, server, sealed)
	return err
}

func (r gitTx) DropGitServerToken(ctx context.Context, server string) (bool, error) {
	return gitDeleted(r.tx.ExecContext(ctx, `DELETE FROM git_server_tokens WHERE server = ?`, server))
}

func (r gitTx) DropGitProjectToken(ctx context.Context, project, server string) (bool, error) {
	return gitDeleted(r.tx.ExecContext(ctx, `DELETE FROM git_project_tokens WHERE project = ? AND server = ?`, project, server))
}

func gitDeleted(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r gitTx) SetGitResult(ctx context.Context, project, server, path, checked, code string, missing []string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE git_remotes SET checked_at = COALESCE(NULLIF(?, '')::timestamptz, checked_at), error = ?, missing = ?
		WHERE server = ? AND path = ? AND repo_id IN (SELECT id FROM git_repos WHERE project = ?)`,
		checked, code, strings.Join(missing, ","), server, path, project)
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

func (r gitTx) TrimGitPulls(ctx context.Context, task int64, keep int) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM git_pull_links WHERE task_id = ? AND (repo_id, number) NOT IN
		(SELECT repo_id, number FROM git_pull_links WHERE task_id = ? ORDER BY number DESC, repo_id LIMIT ?)`, task, task, keep)
	return err
}

func (r gitTx) DropUnlinkedPulls(ctx context.Context, repo int64) ([]int, error) {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_pulls WHERE repo_id = ? AND NOT EXISTS
		(SELECT 1 FROM git_pull_links l WHERE l.repo_id = git_pulls.repo_id AND l.number = git_pulls.number)`, repo); err != nil {
		return nil, err
	}
	return scanNumbers(r.tx.QueryContext(ctx, `SELECT number FROM git_pulls WHERE repo_id = ?`, repo))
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
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM git_project_tokens WHERE project = ?`, project); err != nil {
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
