package issue

import "context"

// RunRepo — порт хранения запусков агентов, программ запуска и настроек запуска проектов: строки, без правил.
type RunRepo interface {
	RunByID(ctx context.Context, id int64) (r *Run, found bool, err error)
	// ActiveRun — идущий запуск карточки (не больше одного).
	ActiveRun(ctx context.Context, task int64) (r *Run, found bool, err error)
	// AgentRun — запуск, который сейчас ведут под этим именем.
	AgentRun(ctx context.Context, agent string) (r *Run, found bool, err error)
	// TaskRuns — последние запуски карточки, новые первыми.
	TaskRuns(ctx context.Context, task int64, limit int) ([]*Run, error)
	// OpenRuns — последний запуск каждой карточки, если он идёт, потерян или не удался.
	OpenRuns(ctx context.Context) ([]*Run, error)
	// QueuedRuns — ждущие запуски, старые первыми; RunnerRuns — идущие запуски программы.
	QueuedRuns(ctx context.Context) ([]*Run, error)
	RunnerRuns(ctx context.Context, runner int64) ([]*Run, error)
	// UnfinishedRuns — идущие и потерянные запуски.
	UnfinishedRuns(ctx context.Context) ([]*Run, error)
	// StaleRuns — номера запусков, которым пора: срок вышел к now, ждут раньше queuedBefore, карточка
	// закрыта или в другом проекте.
	StaleRuns(ctx context.Context, now, queuedBefore string) ([]int64, error)
	// Working — сколько запусков проекта сейчас у программ.
	Working(ctx context.Context, project string) (int, error)
	// RunIssueOf — карточка глазами запуска.
	RunIssueOf(ctx context.Context, task int64) (i RunIssue, found bool, err error)

	LaunchOf(ctx context.Context, project string) (LaunchSettings, error)

	Runners(ctx context.Context) ([]*Runner, error)
	RunnerByID(ctx context.Context, id int64) (r *Runner, found bool, err error)
	RunnerByPrefix(ctx context.Context, prefix string) (r *Runner, hash string, found bool, err error)

	// Launcher — владелец разрешил администратору запускать агентов; Launchers — все такие.
	Launcher(ctx context.Context, user int64) (bool, error)
	Launchers(ctx context.Context) (map[int64]bool, error)

	// AtHome — база та, с которой доска работала в прошлый раз: known == false — ещё не отмечалась, same == false —
	// восстановлена из копии или перенесена. RestoredAt — когда это заметили; пусто — никогда.
	AtHome(ctx context.Context) (known, same bool, err error)
	RestoredAt(ctx context.Context) (string, error)
}

// RunTx — запись над единицей работы. Переводы условны (from — откуда можно): false — запуск уже не там.
type RunTx interface {
	RunRepo
	InsertRun(ctx context.Context, r Run) (int64, error)
	TakeRun(ctx context.Context, id, runner int64, claimHash, agent, role, at, until string) (bool, error)
	// BeatRun отодвигает срок и ставит состояние; at — время начала работы, если её ещё не отмечали.
	BeatRun(ctx context.Context, id int64, from, to, at, until string) (bool, error)
	MoveRun(ctx context.Context, id int64, from, to, stoppedBy string) (bool, error)
	EndRun(ctx context.Context, id int64, from, to, note, stoppedBy, at string) (bool, error)
	SetRunNote(ctx context.Context, id int64, note string) error

	PutLaunch(ctx context.Context, s LaunchSettings) error

	InsertRunner(ctx context.Context, r Runner, hash string) (int64, error)
	RevokeRunner(ctx context.Context, id int64, at string) error
	TouchRunner(ctx context.Context, id int64, at string) error
	// SetRunnerProject добавляет программу в проект или убирает из него.
	SetRunnerProject(ctx context.Context, runner int64, project string, on bool) error

	SetLauncher(ctx context.Context, user int64, on bool, by, at string) (changed bool, err error)
	ClearLaunchers(ctx context.Context) error

	// SetHome отмечает эту базу своей; пустой restoredAt прежнего времени не меняет. MarkCopy отмечает её копией.
	SetHome(ctx context.Context, restoredAt string) error
	MarkCopy(ctx context.Context) error
}
