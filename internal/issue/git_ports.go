package issue

import "context"

type GitReads interface {
	// The stored hash leaves the repository only here.
	GitRepoByPrefix(ctx context.Context, prefix string) (r *GitRepo, hash string, found bool, err error)
	GitRepos(ctx context.Context, project string) ([]*GitRepo, error)
	// GitConnected: has any repository of the project reported its name.
	GitConnected(ctx context.Context, project string) (bool, error)
	// TaskGit returns the branches and commits reported by repositories of @project, newest commit first.
	TaskGit(ctx context.Context, task int64, project string) ([]*GitBranchRow, []*GitCommitRow, error)
	// TaskPulls: the same for pull requests, the newest number first.
	TaskPulls(ctx context.Context, task int64, project string) ([]*GitPullRow, error)
	GitHubSetting(ctx context.Context, project string) (s *GitHubSetting, found bool, err error)
	GitHubSettings(ctx context.Context) ([]*GitHubSetting, error)
	// GitRemotes: every connection of the project, oldest first.
	GitRemotes(ctx context.Context, project string) ([]GitRemoteRow, error)
	// GitOpenPulls: the numbers of the pull requests of a connection kept as open, ascending.
	GitOpenPulls(ctx context.Context, repo int64) ([]int, error)
}

type GitTx interface {
	RefReads
	ProjectOf(ctx context.Context, id int64) (string, bool, error)
	GitRepoByID(ctx context.Context, id int64) (*GitRepo, bool, error)
	GitRepos(ctx context.Context, project string) ([]*GitRepo, error)
	AddGitRepo(ctx context.Context, r *GitRepo, hash string) (int64, error)
	RemoveGitRepo(ctx context.Context, project string, id int64) (name string, found bool, err error)
	TouchGitRepo(ctx context.Context, id int64, name, host, at string, committed bool) error
	AddGitBranch(ctx context.Context, repo, task int64, branch, at string) error
	AddGitCommit(ctx context.Context, repo, task int64, c GitCommit) error
	RemoveGitCommits(ctx context.Context, repo int64, branch string, shas []string) error
	// Keeps a branch that still has commits.
	DropGitBranch(ctx context.Context, repo int64, branch string) error
	TrimGit(ctx context.Context, repo, task int64, commits, branches int) error
	DropProjectGit(ctx context.Context, project string) error
	// SuggestGitRemote never touches the confirmed name.
	SuggestGitRemote(ctx context.Context, repo int64, github string) error
	// ConfirmGitRemote drops the pull requests when the name changes.
	ConfirmGitRemote(ctx context.Context, project string, repo int64, github string) (found bool, err error)
	GitRemoteIs(ctx context.Context, project string, repo int64, github string) (bool, error)
	GitHubSetting(ctx context.Context, project string) (s *GitHubSetting, found bool, err error)
	SaveGitHub(ctx context.Context, project, token string) error
	// DropGitHub removes the token and the pull requests.
	DropGitHub(ctx context.Context, project string) error
	// SetGitHubResult writes every connection confirmed as @github and keeps the previous time when @checked is empty.
	SetGitHubResult(ctx context.Context, project, github, checked, code string) error
	// TrimGitPulls unlinks all but the newest of an issue.
	TrimGitPulls(ctx context.Context, task int64, keep int) error
	// DropUnlinkedPulls returns the numbers that stay.
	DropUnlinkedPulls(ctx context.Context, repo int64) ([]int, error)
	// SaveGitPull replaces the pull request and its issues; a new head commit forgets the tests. It returns them.
	SaveGitPull(ctx context.Context, repo int64, p GitPull, tasks []int64) (tests string, err error)
	DropGitPull(ctx context.Context, repo int64, number int) error
	SetGitTests(ctx context.Context, repo int64, number int, head, tests string) error
}
