package service

import (
	"context"
	"maps"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type typeReads interface {
	issue.TypeReads
	TypeCounts(ctx context.Context) (map[string]int, error)
	ProjectTypeSets(ctx context.Context) (map[string]issue.ProjectTypes, error)
}

type TypeService struct {
	reads    typeReads
	units    issue.AdminRepo
	projects *ProjectService
	acl      Access
}

func NewTypeService(reads typeReads, units issue.AdminRepo, projects *ProjectService, acl Access) *TypeService {
	return &TypeService{reads: reads, units: units, projects: projects, acl: acl}
}

func (s *Service) Types() *TypeService { return s.types }

type IssueTypeDTO struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Level   int      `json:"level"`
	Color   string   `json:"color"`
	Icon    string   `json:"icon"`
	Aliases []string `json:"aliases"`
	// an archived type is offered to no issue
	Archived bool `json:"archived"`
	// the projects that have the type in their set, of those the reader sees
	Projects []string `json:"projects"`
	// how many issues have the type; for an administrator
	Issues *int `json:"issues,omitempty"`
}

type IssueTypeInputDTO = issue.TypeInput

type ProjectTypesDTO struct {
	Types   []string `json:"types"`
	Default string   `json:"default"`
}

type ProjectTypesInputDTO struct {
	ProjectTypesDTO
	Author string `json:"author"`
}

func typeDTO(ctx context.Context, t issue.TaskType) IssueTypeDTO {
	return IssueTypeDTO{Key: t.Key, Name: t.Label, Label: t.Name(i18n.LangOfCtx(ctx)), Level: t.Level, Color: t.Color,
		Icon: t.Icon, Aliases: append([]string{}, t.Aliases...),
		Archived: t.Archived, Projects: []string{}}
}

// List is the dictionary: it says nothing about projects, so everybody reads it.
func (s *TypeService) List(ctx context.Context) ([]IssueTypeDTO, error) {
	all, err := s.reads.Types(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]IssueTypeDTO, len(all))
	for i, t := range all {
		out[i] = typeDTO(ctx, t)
	}
	sets, err := s.reads.ProjectTypeSets(ctx)
	if err != nil {
		return nil, err
	}
	for _, project := range slices.Sorted(maps.Keys(sets)) {
		if !s.acl.CanSee(ctx, project) {
			continue
		}
		for i := range out {
			if slices.Contains(sets[project].Types, out[i].Key) {
				out[i].Projects = append(out[i].Projects, project)
			}
		}
	}
	// the numbers count issues a reader may not see
	if !s.acl.IsAdmin(ctx) {
		return out, nil
	}
	counts, err := s.reads.TypeCounts(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		n := counts[out[i].Key]
		out[i].Issues = &n
	}
	return out, nil
}

// get answers a write with the row as the list gives it.
func (s *TypeService) get(ctx context.Context, key string) (*IssueTypeDTO, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(d IssueTypeDTO) bool { return d.Key == key })
	if i < 0 {
		return nil, i18n.NotFound("err.type.not_found", key)
	}
	return &all[i], nil
}

func (s *TypeService) Create(ctx context.Context, in IssueTypeInputDTO) (*IssueTypeDTO, error) {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return nil, err
	}
	key, err := issue.CreateType(ctx, s.units, in)
	if err != nil {
		return nil, err
	}
	return s.get(ctx, key)
}

func (s *TypeService) Update(ctx context.Context, key string, in IssueTypeInputDTO) (*IssueTypeDTO, error) {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return nil, err
	}
	if err := issue.UpdateType(ctx, s.units, key, in); err != nil {
		return nil, err
	}
	return s.get(ctx, key)
}

func (s *TypeService) Delete(ctx context.Context, key, author string) error {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return err
	}
	return issue.DeleteType(ctx, s.units, key, author)
}

type TypeOrderDTO struct {
	Keys   []string `json:"keys"`
	Author string   `json:"author"`
}

func (s *TypeService) Order(ctx context.Context, in TypeOrderDTO) error {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return err
	}
	return issue.OrderTypes(ctx, s.units, in.Keys, in.Author)
}

// Project is the set of a project, empty while it has every type.
func (s *TypeService) Project(ctx context.Context, project string) (*ProjectTypesDTO, error) {
	p, err := s.projects.Get(ctx, project)
	if err != nil {
		return nil, err
	}
	set, err := s.reads.ProjectTypes(ctx, p.Key)
	if err != nil {
		return nil, err
	}
	return &ProjectTypesDTO{Types: append([]string{}, set.Types...), Default: set.Default}, nil
}

func (s *TypeService) SetProject(ctx context.Context, project string, in ProjectTypesInputDTO) (*ProjectTypesDTO, error) {
	p, err := s.projects.Get(ctx, project)
	if err != nil {
		return nil, err
	}
	if err := s.projects.requireAdminister(ctx, p.Key); err != nil {
		return nil, err
	}
	err = issue.SetProjectTypes(ctx, s.units, p.Key, issue.ProjectTypes{Types: in.Types, Default: in.Default}, in.Author)
	if err != nil {
		return nil, err
	}
	return s.Project(ctx, p.Key)
}
