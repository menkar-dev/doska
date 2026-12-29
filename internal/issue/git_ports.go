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
}
