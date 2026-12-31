package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type TypeService struct {
	reads    issue.TypeReads
	units    issue.AdminRepo
	projects *ProjectService
	acl      Access
}

func NewTypeService(reads issue.TypeReads, units issue.AdminRepo, projects *ProjectService, acl Access) *TypeService {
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
}

type IssueTypeInputDTO struct {
	Key     string    `json:"key"`
	Name    *string   `json:"name"`
	Icon    *string   `json:"icon"`
	Color   *string   `json:"color"`
	Level   *int      `json:"level"`
	Pos     *int      `json:"pos"`
	Aliases *[]string `json:"aliases"`
	Author  string    `json:"author"`
}

func (in IssueTypeInputDTO) model() issue.TypeInput {
	return issue.TypeInput{Key: in.Key, Name: in.Name, Icon: in.Icon, Color: in.Color, Level: in.Level, Pos: in.Pos,
		Aliases: in.Aliases, Author: in.Author}
}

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
		Icon: t.Icon, Aliases: append([]string{}, t.Aliases...)}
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
	return out, nil
}

func (s *TypeService) get(ctx context.Context, key string) (*IssueTypeDTO, error) {
	all, err := s.reads.Types(ctx)
	if err != nil {
		return nil, err
	}
	t, _ := all.Find(key)
	d := typeDTO(ctx, t)
	return &d, nil
}

func (s *TypeService) Create(ctx context.Context, in IssueTypeInputDTO) (*IssueTypeDTO, error) {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return nil, err
	}
	key, err := issue.CreateType(ctx, s.units, in.model())
	if err != nil {
		return nil, err
	}
	return s.get(ctx, key)
}

func (s *TypeService) Update(ctx context.Context, key string, in IssueTypeInputDTO) (*IssueTypeDTO, error) {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return nil, err
	}
	if err := issue.UpdateType(ctx, s.units, key, in.model()); err != nil {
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
