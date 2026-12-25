package service

import (
	"context"
	"strconv"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// SprintTasks — домен задач для спринтов: состав и итог пакета планирования, пока домен не перенесён.
type SprintTasks interface {
	TaskLister
	Batched(ctx context.Context, ids []int64, dry bool, out *issue.BatchOut) (*store.BulkResult, error)
}

// SprintService — сценарии спринтов, их истории и планирования над портами.
type SprintService struct {
	repo  issue.SprintRepo  // чтения вне транзакции
	units issue.SprintUnits // граница транзакции записей
	plans issue.PlanRepo    // пакет правок задач при планировании
	tasks SprintTasks       // состав спринта, поиск задач истории, итог пакета
	acl   Access
	today func() string // «сегодня» хранилища: от него зависят дни до конца
}

func NewSprintService(repo issue.SprintRepo, units issue.SprintUnits, plans issue.PlanRepo, tasks SprintTasks, acl Access, today func() string) *SprintService {
	return &SprintService{repo: repo, units: units, plans: plans, tasks: tasks, acl: acl, today: today}
}

func (s *Service) Sprints() *SprintService { return s.sprints }

// mark ставит дни до конца на сегодня: репозиторий их не знает.
func (s *SprintService) mark(ss ...*issue.Sprint) {
	today := s.today()
	for _, sp := range ss {
		sp.MarkDaysLeft(today)
	}
}

func (s *SprintService) sprint(ctx context.Context, id int64) (*issue.Sprint, error) {
	sp, err := issue.LoadSprint(ctx, s.repo, id)
	if err != nil {
		return nil, err
	}
	s.mark(sp)
	return sp, nil
}

// Get — спринт с числами по видимому составу.
func (s *SprintService) Get(ctx context.Context, id int64) (*SprintDTO, error) {
	sp, err := s.sprint(ctx, id)
	if err != nil {
		return nil, err
	}
	return sprintDTO(sp), nil
}

// List — открытые спринты в порядке доски; closed — и закрытые.
func (s *SprintService) List(ctx context.Context, closed bool) ([]*SprintDTO, error) {
	ss, err := s.repo.Sprints(ctx, closed)
	if err != nil {
		return nil, err
	}
	s.mark(ss...)
	return sprintDTOs(ss), nil
}

// Closed — закрытые спринты, свежие сверху: для velocity и отчётов.
func (s *SprintService) Closed(ctx context.Context) ([]*SprintDTO, error) {
	ss, err := s.repo.ClosedSprints(ctx)
	if err != nil {
		return nil, err
	}
	return sprintDTOs(ss), nil
}

// Active — идущий спринт доски или nil.
func (s *SprintService) Active(ctx context.Context) (*SprintDTO, error) {
	sp, found, err := s.repo.ActiveSprint(ctx)
	if err != nil || !found || sp.Demo {
		return nil, err
	}
	s.mark(sp)
	return sprintDTO(sp), nil
}

// Quick — куда «→ Sprint N» кладёт задачу одним щелчком: идущий, а без него ближайший запланированный; без открытых — nil.
func (s *SprintService) Quick(ctx context.Context) (*SprintDTO, error) {
	open, err := s.repo.Sprints(ctx, false)
	if err != nil {
		return nil, err
	}
	sp := issue.QuickSprint(open)
	if sp != nil {
		s.mark(sp)
	}
	return sprintDTO(sp), nil
}

// ID — номер спринта по номеру, имени или слову active/current/next: для инструментов MCP и отчётов.
func (s *SprintService) ID(ctx context.Context, ref string) (int64, error) {
	return issue.SprintRef(ctx, s.repo, ref)
}

// Tasks — задачи спринта по рангу, вместе с закрытыми.
func (s *SprintService) Tasks(ctx context.Context, id int64) ([]*store.Task, error) {
	return s.tasks.List(ctx, store.Filter{Sprint: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}

// Burndown — точки по дням (issue.SprintBurndown).
func (s *SprintService) Burndown(ctx context.Context, id int64) ([]BurnDayDTO, error) {
	days, err := issue.SprintBurndown(ctx, s.repo, id, s.acl.SeesAll(ctx), s.today())
	if err != nil {
		return nil, err
	}
	return burnDayDTOs(days), nil
}

// CanManage — управляет ли пользователь спринтом id (0 — вправе ли завести новый); интерфейс по нему прячет кнопки.
func (s *SprintService) CanManage(ctx context.Context, id int64) bool {
	return s.requireManage(ctx, id) == nil
}

// requireManage — спринт общий для проектов: manage_sprints нужно в каждом проекте его задач, а у пустого
// (и нового) — хотя бы в одном.
func (s *SprintService) requireManage(ctx context.Context, id int64) error {
	if w := s.acl.Writer(ctx); w == nil || w.Admin {
		return nil
	}
	var projects []string
	if id != 0 {
		var err error
		if projects, err = s.repo.SprintProjects(ctx, id); err != nil {
			return err
		}
	}
	return s.acl.CanAll(ctx, issue.PermManageSprints, projects)
}

// Create заводит запланированный спринт; наружу — перечитанный DTO.
func (s *SprintService) Create(ctx context.Context, in SprintInputDTO) (*SprintDTO, error) {
	if err := s.requireManage(ctx, 0); err != nil {
		return nil, err
	}
	id, adopted, err := issue.CreateSprint(ctx, s.units, in.model())
	if err != nil {
		return nil, err
	}
	sp, err := s.Get(ctx, id)
	if err == nil {
		sp.AdoptedInto, sp.Adopted, sp.Skipped = adopted.Into, adopted.Tasks, adopted.Skipped
	}
	return sp, err
}

// Update правит имя, цель, даты и ёмкость запланированного или идущего спринта.
func (s *SprintService) Update(ctx context.Context, id int64, in SprintInputDTO) (*SprintDTO, error) {
	if err := s.requireManage(ctx, id); err != nil {
		return nil, err
	}
	if err := issue.UpdateSprint(ctx, s.units, id, in.model()); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// Start запускает запланированный спринт.
func (s *SprintService) Start(ctx context.Context, id int64, in SprintInputDTO) (*SprintDTO, error) {
	if err := s.requireManage(ctx, id); err != nil {
		return nil, err
	}
	if err := issue.StartSprint(ctx, s.units, id, in.model()); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// Complete завершает идущий спринт; спринт в ответе перечитан: числа зависят от принципала.
func (s *SprintService) Complete(ctx context.Context, id int64, in CompleteInputDTO) (*CompleteResultDTO, error) {
	if err := s.requireManage(ctx, id); err != nil {
		return nil, err
	}
	res, err := issue.CompleteSprint(ctx, s.units, id, in.model())
	if err != nil {
		return nil, err
	}
	sp, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return &CompleteResultDTO{Sprint: sp, Moved: res.Moved, MovedTo: res.MovedTo, NextSprint: res.NextSprint,
		AdoptedInto: res.Adopted.Into, Adopted: res.Adopted.Tasks, Skipped: res.Adopted.Skipped}, nil
}

// Delete удаляет запланированный спринт; его задачи уходят в бэклог с подтверждением числа.
func (s *SprintService) Delete(ctx context.Context, id int64, confirm int, author string) error {
	if err := s.requireManage(ctx, id); err != nil {
		return err
	}
	return issue.DeleteSprint(ctx, s.units, id, confirm, author)
}

// Plan — добавить и вынуть задачи спринта одним пакетом; права на каждую задачу проверяет сам пакет.
func (s *SprintService) Plan(ctx context.Context, id int64, in PlanInputDTO) (*PlanResultDTO, error) {
	run, err := issue.Plan(ctx, s.plans, s.repo, id, in.model())
	if err != nil {
		return nil, err
	}
	res, err := s.tasks.Batched(ctx, run.IDs, in.DryRun, run.Out)
	if err != nil {
		return nil, err
	}
	after, velocity, err := run.Summary(ctx, s.plans)
	if err != nil {
		return nil, err
	}
	s.mark(run.Sprint)
	return &PlanResultDTO{Sprint: sprintDTO(run.Sprint), DryRun: in.DryRun, Count: res.Count, Tasks: NewTaskDTOs(res.Tasks),
		Failures: []store.BulkFailure{}, Warnings: res.Warnings, After: SprintLoadDTO{Points: after.Points, Tasks: after.Tasks},
		Velocity: velocity}, nil
}
