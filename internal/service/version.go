package service

import (
	"context"
	"github.com/menkar-dev/doska/internal/i18n"
	"strconv"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// TaskLister — чтение списка задач: версии берут у домена задач свой состав, пока он не перенесён.
type TaskLister interface {
	List(ctx context.Context, f store.Filter) ([]*store.Task, error)
}

// VersionService — сценарии версий (релизов) над портами.
type VersionService struct {
	repo     issue.VersionRepo   // чтения вне транзакции
	units    issue.AdminRepo     // граница транзакции записей
	projects issue.ProjectReader // есть ли проект
	tasks    TaskLister          // состав версии
	acl      Access
	today    func() string // «сегодня» хранилища: от него зависит просрочка
}

func NewVersionService(repo issue.VersionRepo, units issue.AdminRepo, projects issue.ProjectReader, tasks TaskLister, acl Access, today func() string) *VersionService {
	return &VersionService{repo: repo, units: units, projects: projects, tasks: tasks, acl: acl, today: today}
}

func (s *Service) Versions() *VersionService { return s.versions }

func (s *VersionService) canSee(ctx context.Context) func(string) bool {
	return func(p string) bool { return s.acl.CanSee(ctx, p) }
}

// mark ставит просрочку на сегодня: репозиторий её не знает.
func (s *VersionService) mark(vs ...*issue.Version) {
	today := s.today()
	for _, v := range vs {
		v.MarkOverdue(today)
	}
}

func (s *VersionService) version(ctx context.Context, id int64) (*issue.Version, error) {
	v, err := issue.LoadVisibleVersion(ctx, s.repo, s.canSee(ctx), id)
	if err != nil {
		return nil, err
	}
	s.mark(v)
	return v, nil
}

// Get — версия с прогрессом; чужой проект — как будто её нет.
func (s *VersionService) Get(ctx context.Context, id int64) (*VersionDTO, error) {
	v, err := s.version(ctx, id)
	if err != nil {
		return nil, err
	}
	return versionDTO(v), nil
}

// List — версии проекта в порядке выпуска; released — и выпущенные.
func (s *VersionService) List(ctx context.Context, project string, released bool) ([]*VersionDTO, error) {
	vs, err := issue.ProjectVersions(ctx, s.projects, s.repo, s.canSee(ctx), project, released)
	if err != nil {
		return nil, err
	}
	s.mark(vs...)
	return versionDTOs(vs), nil
}

// Tasks — задачи версии по рангу, вместе с закрытыми.
func (s *VersionService) Tasks(ctx context.Context, id int64) ([]*store.Task, error) {
	return s.tasks.List(ctx, store.Filter{FixVersion: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}

// ReleaseTargets — куда можно унести хвост версии: сначала ближайшая невыпущенная, потом остальные.
func (s *VersionService) ReleaseTargets(ctx context.Context, id int64) ([]*VersionDTO, error) {
	v, err := s.version(ctx, id)
	if err != nil {
		return nil, err
	}
	open, err := s.repo.UnreleasedVersions(ctx, v.Project, id)
	if err != nil {
		return nil, err
	}
	s.mark(open...)
	return versionDTOs(issue.ReleaseTargets(open, v)), nil
}

// ID — номер версии по номеру или по имени в проекте: для инструментов MCP.
func (s *VersionService) ID(ctx context.Context, project, ref string) (int64, error) {
	return issue.VersionRef(ctx, s.repo, func(id int64) error {
		_, err := issue.LoadVisibleVersion(ctx, s.repo, s.canSee(ctx), id)
		return err
	}, project, ref)
}

// requireAdminister — релизами проекта распоряжается тот, у кого в нём administer.
func (s *VersionService) requireAdminister(ctx context.Context, project string) error {
	return s.acl.Writer(ctx).Require(issue.PermAdminister, project)
}

// requireVersion — то же по номеру версии; невидимая версия отвечает как несуществующая.
func (s *VersionService) requireVersion(ctx context.Context, id int64) error {
	w := s.acl.Writer(ctx)
	if w == nil {
		return nil
	}
	v, found, err := s.repo.Version(ctx, id)
	if err != nil {
		return err
	}
	if !found || !w.CanSee(v.Project) {
		return i18n.NotFound("err.nf.version_id", id)
	}
	if !w.Can(issue.PermAdminister, v.Project) {
		return issue.ForbiddenPerm(issue.PermAdminister, v.Project)
	}
	return nil
}

// Create — новая версия; наружу — перечитанный DTO.
func (s *VersionService) Create(ctx context.Context, project string, in VersionInputDTO) (*VersionDTO, error) {
	if err := s.requireAdminister(ctx, project); err != nil {
		return nil, err
	}
	id, err := issue.CreateVersion(ctx, s.units, project, in.model())
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// Update правит имя, описание и даты.
func (s *VersionService) Update(ctx context.Context, id int64, in VersionInputDTO) (*VersionDTO, error) {
	if err := s.requireVersion(ctx, id); err != nil {
		return nil, err
	}
	if err := issue.UpdateVersion(ctx, s.units, id, in.model()); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// Release выпускает версию; хвост уходит туда, куда выбрано.
func (s *VersionService) Release(ctx context.Context, id int64, in ReleaseInputDTO) (*ReleaseResultDTO, error) {
	if err := s.requireVersion(ctx, id); err != nil {
		return nil, err
	}
	res, err := issue.ReleaseVersion(ctx, s.units, id, in.model())
	if err != nil {
		return nil, err
	}
	v, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return &ReleaseResultDTO{Version: v, Moved: res.Moved, MovedTo: res.MovedTo}, nil
}

func (s *VersionService) Unrelease(ctx context.Context, id int64, author string) (*VersionDTO, error) {
	if err := s.requireVersion(ctx, id); err != nil {
		return nil, err
	}
	if err := issue.UnreleaseVersion(ctx, s.units, id, author); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func (s *VersionService) Delete(ctx context.Context, id int64, confirm int, author string) error {
	if err := s.requireVersion(ctx, id); err != nil {
		return err
	}
	return issue.DeleteVersion(ctx, s.units, id, confirm, author)
}
