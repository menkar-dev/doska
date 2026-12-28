package issue

import "context"

type RunRepo interface {
	RunByID(ctx context.Context, id int64) (r *Run, found bool, err error)
	ActiveRun(ctx context.Context, task int64) (r *Run, found bool, err error)
	AgentRun(ctx context.Context, agent string) (r *Run, found bool, err error)
	TaskRuns(ctx context.Context, task int64, limit int) ([]*Run, error)
	OpenRuns(ctx context.Context) ([]*Run, error)
	QueuedRuns(ctx context.Context) ([]*Run, error)
	RunnerRuns(ctx context.Context, runner int64) ([]*Run, error)
	UnfinishedRuns(ctx context.Context) ([]*Run, error)
	StaleRuns(ctx context.Context, now, queuedBefore string) ([]int64, error)
	Working(ctx context.Context, project string) (int, error)
	RunIssueOf(ctx context.Context, task int64) (i RunIssue, found bool, err error)

	LaunchOf(ctx context.Context, project string) (LaunchSettings, error)

	Runners(ctx context.Context) ([]*Runner, error)
	RunnerByID(ctx context.Context, id int64) (r *Runner, found bool, err error)
	RunnerByPrefix(ctx context.Context, prefix string) (r *Runner, hash string, found bool, err error)

	Launcher(ctx context.Context, user int64) (bool, error)
	Launchers(ctx context.Context) (map[int64]bool, error)

	AtHome(ctx context.Context) (known, same bool, err error)
	RestoredAt(ctx context.Context) (string, error)
}

type RunTx interface {
	RunRepo
	InsertRun(ctx context.Context, r Run) (int64, error)
	TakeRun(ctx context.Context, id, runner int64, claimHash, agent, role, at, until string) (bool, error)
	BeatRun(ctx context.Context, id int64, from, to, at, until string) (bool, error)
	MoveRun(ctx context.Context, id int64, from, to, stoppedBy string) (bool, error)
	EndRun(ctx context.Context, id int64, from, to, note, stoppedBy, at string) (bool, error)
	SetRunNote(ctx context.Context, id int64, note string) error

	PutLaunch(ctx context.Context, s LaunchSettings) error

	InsertRunner(ctx context.Context, r Runner, hash string) (int64, error)
	RevokeRunner(ctx context.Context, id int64, at string) error
	TouchRunner(ctx context.Context, id int64, at string) error
	SetRunnerProject(ctx context.Context, runner int64, project string, on bool) error

	SetLauncher(ctx context.Context, user int64, on bool, by, at string) (changed bool, err error)
	ClearLaunchers(ctx context.Context) error

	SetHome(ctx context.Context, restoredAt string) error
	MarkCopy(ctx context.Context) error
}
