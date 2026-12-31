package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
)

type FieldService struct {
	reads    issue.ValueReads
	units    issue.AdminRepo
	projects *ProjectService
	acl      Access
}

func NewFieldService(reads issue.ValueReads, units issue.AdminRepo, projects *ProjectService, acl Access) *FieldService {
	return &FieldService{reads: reads, units: units, projects: projects, acl: acl}
}

func (s *Service) Fields() *FieldService { return s.fields }

func (s *FieldService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

// Registry is the system fields followed by the custom ones; archived ones are for an administrator who asks.
func (s *FieldService) Registry(ctx context.Context, archived bool) ([]jql.ApiField, error) {
	if archived {
		if err := s.requireAdmin(ctx); err != nil {
			return nil, err
		}
	}
	defs, err := s.reads.CustomFields(ctx)
	if err != nil {
		return nil, err
	}
	out := jql.RegistryJSON()
	for _, d := range defs {
		if !d.Archived || archived {
			out = append(out, customField(d))
		}
	}
	return out, nil
}

func (s *FieldService) get(ctx context.Context, key string) (*jql.ApiField, error) {
	defs, err := s.reads.CustomFields(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range defs {
		if d.Key == key {
			f := customField(d)
			return &f, nil
		}
	}
	return nil, nil
}

func (s *FieldService) Create(ctx context.Context, in FieldInputDTO) (*jql.ApiField, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	key, err := issue.CreateField(ctx, s.units, in.model(), jql.Reserved)
	if err != nil {
		return nil, err
	}
	return s.get(ctx, key)
}

func (s *FieldService) Update(ctx context.Context, key string, in FieldInputDTO) (*jql.ApiField, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := issue.UpdateField(ctx, s.units, key, in.model(), jql.Reserved); err != nil {
		return nil, err
	}
	return s.get(ctx, key)
}

// Archive hides the field; the values stay.
func (s *FieldService) Archive(ctx context.Context, key, author string) (*jql.ApiField, error) {
	yes := true
	return s.Update(ctx, key, FieldInputDTO{Archived: &yes, Author: author})
}
