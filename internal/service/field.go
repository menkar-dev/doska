package service

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
)

type fieldUsage interface {
	FieldUsage(ctx context.Context) (map[string]map[string]int, error)
}

type FieldService struct {
	usage    fieldUsage
	reads    issue.ValueReads
	units    issue.AdminRepo
	projects *ProjectService
	acl      Access
}

func NewFieldService(reads issue.ValueReads, usage fieldUsage, units issue.AdminRepo, projects *ProjectService, acl Access) *FieldService {
	return &FieldService{reads: reads, usage: usage, units: units, projects: projects, acl: acl}
}

func (s *Service) Fields() *FieldService { return s.fields }

func (s *FieldService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

// custom is the fields the reader may learn of.
func (s *FieldService) custom(ctx context.Context) ([]issue.FieldDef, error) {
	defs, err := s.reads.CustomFields(ctx)
	return slices.DeleteFunc(slices.Clone(defs), func(d issue.FieldDef) bool { return !d.VisibleTo(ctx) }), err
}

// Registry is the system fields followed by the custom ones; archived ones are for an administrator who asks.
func (s *FieldService) Registry(ctx context.Context, archived bool) ([]jql.ApiField, error) {
	if archived {
		if err := s.requireAdmin(ctx); err != nil {
			return nil, err
		}
	}
	defs, err := s.custom(ctx)
	if err != nil {
		return nil, err
	}
	out := jql.RegistryJSON()
	for _, d := range defs {
		if !d.Archived || archived {
			out = append(out, customField(ctx, d))
		}
	}
	return out, nil
}

// Custom is the custom fields with the number of issues holding each, archived fields last; for administrators.
func (s *FieldService) Custom(ctx context.Context) ([]FieldRowDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	defs, err := s.reads.CustomFields(ctx)
	if err != nil {
		return nil, err
	}
	used, err := s.usage.FieldUsage(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(defs, func(a, b issue.FieldDef) int {
		if a.Archived != b.Archived {
			if a.Archived {
				return 1
			}
			return -1
		}
		return 0
	})
	out := make([]FieldRowDTO, len(defs))
	for i, d := range defs {
		out[i] = FieldRowDTO{ApiField: customField(ctx, d), UsageBy: used[d.Key]}
		for _, n := range used[d.Key] {
			out[i].Usage += n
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
			f := customField(ctx, d)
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

func (s *FieldService) Order(ctx context.Context, in FieldOrderDTO) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.OrderFields(ctx, s.units, in.Keys, in.Author)
}

// Archive hides the field; the values stay.
func (s *FieldService) Archive(ctx context.Context, key, author string) (*jql.ApiField, error) {
	yes := true
	return s.Update(ctx, key, FieldInputDTO{Archived: &yes, Author: author})
}

// Delete removes an archived field with its values in the issues and says how many issues had one.
func (s *FieldService) Delete(ctx context.Context, key, author string, seen *issue.FieldTold) (int, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return 0, err
	}
	return issue.DeleteField(ctx, s.units, key, author, seen)
}
