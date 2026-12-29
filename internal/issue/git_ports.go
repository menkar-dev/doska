package issue

import "context"

type GitReads interface {
	// The stored hash leaves the repository only here.
	GitRepoByPrefix(ctx context.Context, prefix string) (r *GitRepo, hash string, found bool, err error)
	// GitConnected: has any repository of the project a name.
	GitConnected(ctx context.Context, project string) (bool, error)
	// TaskGit returns the branches and commits of repositories of @project, newest commit first.
	TaskGit(ctx context.Context, task int64, project string) ([]*GitBranchRow, []*GitCommitRow, error)
	// TaskPulls: the same for pull requests, the newest number first.
	TaskPulls(ctx context.Context, task int64, project string) ([]*GitPullRow, error)
	// GitRemotes: every connection of the project, oldest first.
	GitRemotes(ctx context.Context, project string) ([]GitRemoteRow, error)
	// GitRemoteProjects: the projects that read a repository of the server.
	GitRemoteProjects(ctx context.Context, server string) ([]string, error)
	GitServerToken(ctx context.Context, server string) (t *GitServerToken, found bool, err error)
	// GitProjectToken: the sealed token a project had of its own.
	GitProjectToken(ctx context.Context, project, server string) (sealed string, found bool, err error)
	GitProjectTokens(ctx context.Context, server string) ([]string, error)
	// GitOpenPulls: the numbers of the pull requests of a connection kept as open, ascending.
	GitOpenPulls(ctx context.Context, repo int64) ([]int, error)
	// GitHeads: the commit each branch of a connection was last read at.
	GitHeads(ctx context.Context, repo int64) (map[string]string, error)
}

type GitTx interface {
	RefReads
	ProjectOf(ctx context.Context, id int64) (string, bool, error)
	GitRepoByID(ctx context.Context, id int64) (*GitRepo, bool, error)
	GitRemotes(ctx context.Context, project string) ([]GitRemoteRow, error)
	AddGitRepo(ctx context.Context, r *GitRepo, hash string) (int64, error)
	// AddGitServerRepo makes a connection without a hook token.
	AddGitServerRepo(ctx context.Context, project, name, at string) (int64, error)
	RemoveGitRepo(ctx context.Context, project string, id int64) (name string, found bool, err error)
	TouchGitRepo(ctx context.Context, id int64, name, host, at string, committed bool) error
	// AddGitBranch: @server marks what the server told, @total is its count of commits, 0 unknown.
	AddGitBranch(ctx context.Context, repo, task int64, branch, at string, server bool, total int) error
	AddGitCommit(ctx context.Context, repo, task int64, c GitCommit, server bool) error
	RemoveGitCommits(ctx context.Context, repo int64, branch string, shas []string) error
	// KeepGitServerCommits drops the other commits the server told of the branch.
	MoveGitCommits(ctx context.Context, repo int64, branch string, shas, listed []string) error
	KeepGitServerCommits(ctx context.Context, repo int64, branch string, shas []string) error
	// KeepGitServerBranches forgets the heads of other branches and those of the server's left without commits.
	KeepGitServerBranches(ctx context.Context, repo int64, branches []string) error
	SetGitHead(ctx context.Context, repo int64, branch, head string) error
	// Keeps a branch that still has commits.
	DropGitBranch(ctx context.Context, repo int64, branch string) error
	TrimGit(ctx context.Context, repo, task int64, commits, branches int) error
	DropProjectGit(ctx context.Context, project string) error
	// SuggestGitRemote never touches the repository being read.
	SuggestGitRemote(ctx context.Context, repo int64, server, path string) error
	// SetGitRemote drops what was read from another repository.
	SetGitRemote(ctx context.Context, project string, repo int64, server, path string) (found bool, err error)
	GitRemoteIs(ctx context.Context, project string, repo int64, server, path string) (bool, error)
	GitServerToken(ctx context.Context, server string) (t *GitServerToken, found bool, err error)
	SaveGitServerToken(ctx context.Context, server, sealed, expires string) error
	DropGitServerToken(ctx context.Context, server string) (found bool, err error)
	// SetGitServerState writes only while @sealed is still the token; an empty @expires keeps the former.
	SetGitServerState(ctx context.Context, server, sealed, state, expires string) error
	GitProjectToken(ctx context.Context, project, server string) (sealed string, found bool, err error)
	DropGitProjectToken(ctx context.Context, project, server string) (found bool, err error)
	// SetGitResult writes every connection reading @path and keeps the previous time when @checked is empty.
	SetGitResult(ctx context.Context, project, server, path, checked, code string, missing []string) error
	// TrimGitPulls unlinks all but the newest of an issue.
	TrimGitPulls(ctx context.Context, task int64, keep int) error
	// DropUnlinkedPulls returns the numbers that stay.
	DropUnlinkedPulls(ctx context.Context, repo int64) ([]int, error)
	// SaveGitPull replaces the pull request and its issues; a new head commit forgets the tests. It returns them.
	SaveGitPull(ctx context.Context, repo int64, p GitPull, tasks []int64) (tests string, err error)
	DropGitPull(ctx context.Context, repo int64, number int) error
	SetGitTests(ctx context.Context, repo int64, number int, head, tests string) error
}
