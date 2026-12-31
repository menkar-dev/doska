package service

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/issue"
)

// scope answers for a hidden project as for a missing one; a simple project keeps its own card.
func (s *FieldService) scope(ctx context.Context, project, typ string) (string, string, error) {
	typ, err := issue.NormType(typ)
	if err != nil || project == "" {
		return project, typ, err
	}
	p, err := s.projects.Get(ctx, project)
	if err != nil {
		return "", "", err
	}
	return p.Key, typ, nil
}

// Screen is what holds for the issues of the project and type; "" is any.
func (s *FieldService) Screen(ctx context.Context, project, typ string) (*ScreenDTO, error) {
	project, typ, err := s.scope(ctx, project, typ)
	if err != nil {
		return nil, err
	}
	rows, err := s.reads.ScreenRows(ctx)
	if err != nil {
		return nil, err
	}
	custom, err := s.reads.CustomFields(ctx)
	if err != nil {
		return nil, err
	}
	own := slices.ContainsFunc(rows, func(r issue.ScreenRow) bool { return r.Project == project && r.Type == typ })
	return screenDTO(project, typ, own, issue.ResolveScreen(rows, custom, project, typ)), nil
}

// SetScreen needs the administer right of the project, for any project an administrator of the board.
func (s *FieldService) SetScreen(ctx context.Context, in ScreenInputDTO) (*ScreenDTO, error) {
	project, typ, err := s.scope(ctx, in.Project, in.Type)
	if err != nil {
		return nil, err
	}
	if project == "" {
		err = s.requireAdmin(ctx)
	} else {
		err = s.projects.requireAdminister(ctx, project)
	}
	if err != nil {
		return nil, err
	}
	if project != "" {
		if p, err := s.projects.Get(ctx, project); err != nil {
			return nil, err
		} else if p.Mode == "simple" {
			return nil, issue.ErrSimpleScreen(project)
		}
	}
	err = issue.SetScreen(ctx, s.units, issue.ScreenInput{Project: project, Type: typ, Fields: in.Fields, Author: in.Author})
	if err != nil {
		return nil, err
	}
	return s.Screen(ctx, project, typ)
}

// screenOf is the order an issue page shows its fields in; nil while nothing differs from the built-in screen.
func (s *FieldService) screenOf(ctx context.Context, project, typ string) ([]string, issue.Screen, error) {
	rows, err := s.reads.ScreenRows(ctx)
	if err != nil {
		return nil, nil, err
	}
	custom, err := s.reads.CustomFields(ctx)
	if err != nil {
		return nil, nil, err
	}
	screen := issue.ResolveScreen(rows, custom, project, typ)
	if len(rows) == 0 && !slices.ContainsFunc(custom, func(d issue.FieldDef) bool { return !d.Archived }) {
		return nil, screen, nil
	}
	return screen.Shown(), screen, nil
}
