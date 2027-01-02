package service

import (
	"context"
	"strconv"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// until the issue domain moves out of the store
type SprintTasks interface {
	TaskLister
	Batched(ctx context.Context, ids []int64, dry bool, out *issue.BatchOut) (*store.BulkResult, error)
}

type SprintService struct {
	repo  issue.SprintRepo
	units issue.SprintUnits
	plans issue.PlanRepo
	tasks SprintTasks
	acl   Access
	today func() string
}

func NewSprintService(repo issue.SprintRepo, units issue.SprintUnits, plans issue.PlanRepo, tasks SprintTasks, acl Access, today func() string) *SprintService {
	return &SprintService{repo: repo, units: units, plans: plans, tasks: tasks, acl: acl, today: today}
}

func (s *Service) Sprints() *SprintService { return s.sprints }

// The repository does not know the days left.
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

func (s *SprintService) Get(ctx context.Context, id int64) (*SprintDTO, error) {
	sp, err := s.sprint(ctx, id)
	if err != nil {
		return nil, err
	}
	return sprintDTO(sp), nil
}

func (s *SprintService) List(ctx context.Context, closed bool) ([]*SprintDTO, error) {
	ss, err := s.repo.Sprints(ctx, closed)
	if err != nil {
		return nil, err
	}
	s.mark(ss...)
	return sprintDTOs(ss), nil
}

func (s *SprintService) Closed(ctx context.Context) ([]*SprintDTO, error) {
	ss, err := s.repo.ClosedSprints(ctx)
	if err != nil {
		return nil, err
	}
	return sprintDTOs(ss), nil
}

func (s *SprintService) Active(ctx context.Context) (*SprintDTO, error) {
	sp, found, err := s.repo.ActiveSprint(ctx)
	if err != nil || !found || sp.Demo {
		return nil, err
	}
	s.mark(sp)
	return sprintDTO(sp), nil
}

// the active sprint, else the nearest planned one; nil without open ones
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

func (s *SprintService) ID(ctx context.Context, ref string) (int64, error) {
	return issue.SprintRef(ctx, s.repo, ref)
}

func (s *SprintService) Tasks(ctx context.Context, id int64) ([]*store.Task, error) {
	return s.tasks.List(ctx, store.Filter{Sprint: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}

func (s *SprintService) Burndown(ctx context.Context, id int64) ([]BurnDayDTO, error) {
	days, err := issue.SprintBurndown(ctx, s.repo, id, s.acl.SeesAll(ctx), s.today())
	if err != nil {
		return nil, err
	}
	return burnDayDTOs(days), nil
}

// id 0 asks about creating a new one
func (s *SprintService) CanManage(ctx context.Context, id int64) bool {
	return s.requireManage(ctx, id) == nil
}

// A sprint is shared: manage_sprints is needed in every project of its issues, in one for an empty or new one.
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

func (s *SprintService) Update(ctx context.Context, id int64, in SprintInputDTO) (*SprintDTO, error) {
	if err := s.requireManage(ctx, id); err != nil {
		return nil, err
	}
	if err := issue.UpdateSprint(ctx, s.units, id, in.model()); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func (s *SprintService) Start(ctx context.Context, id int64, in SprintInputDTO) (*SprintDTO, error) {
	if err := s.requireManage(ctx, id); err != nil {
		return nil, err
	}
	if err := issue.StartSprint(ctx, s.units, id, in.model()); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// read again because the numbers depend on the principal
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
	return &CompleteResultDTO{Sprint: sp, Moved: res.Moved, MovedTo: res.MovedTo, NextSprint: res.NextSprint, Archived: res.Archived,
		AdoptedInto: res.Adopted.Into, Adopted: res.Adopted.Tasks, Skipped: res.Adopted.Skipped}, nil
}

// confirm is the number of issues
func (s *SprintService) Delete(ctx context.Context, id int64, confirm int, author string) error {
	if err := s.requireManage(ctx, id); err != nil {
		return err
	}
	return issue.DeleteSprint(ctx, s.units, id, confirm, author)
}

// The package checks the rights per issue itself.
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
