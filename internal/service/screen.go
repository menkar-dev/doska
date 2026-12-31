package service

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/issue"
)

// scope answers for a hidden project as for a missing one; the project is nil for "any".
func (s *FieldService) scope(ctx context.Context, project, typ string) (*ProjectDTO, string, error) {
	types, err := s.reads.Types(ctx)
	if err != nil {
		return nil, "", err
	}
	typ, err = types.Norm(typ)
	if err != nil || project == "" {
		return nil, typ, err
	}
	p, err := s.projects.Get(ctx, project)
	if err != nil {
		return nil, "", err
	}
	return p, typ, nil
}

// Screen is what holds for the issues of the project and type; "" is any.
func (s *FieldService) Screen(ctx context.Context, project, typ string) (*ScreenDTO, error) {
	p, typ, err := s.scope(ctx, project, typ)
	if err != nil {
		return nil, err
	}
	if p != nil {
		project = p.Key
	}
	rows, err := s.reads.ScreenRows(ctx)
	if err != nil {
		return nil, err
	}
	custom, err := s.custom(ctx)
	if err != nil {
		return nil, err
	}
	out := screenDTO(project, typ, slices.ContainsFunc(rows, func(r issue.ScreenRow) bool {
		return r.Project == project && r.Type == typ && !slices.Contains(r.Simple, project)
	}),
		issue.ResolveScreen(rows, custom, project, typ))
	out.Ordered = !slices.EqualFunc(out.Fields, issue.ResolveScreen(nil, custom, project, typ), func(a ScreenFieldDTO, b issue.ScreenField) bool { return a.Key == b.Key })
	return out, nil
}

// Configured: is there any line of a field configuration.
func (s *FieldService) Configured(ctx context.Context) (bool, error) {
	rows, err := s.reads.ScreenRows(ctx)
	return len(rows) > 0, err
}

// Offered are those of the fields that one of the projects shows for some issue type.
func (s *FieldService) Offered(ctx context.Context, projects, fields []string) ([]string, error) {
	rows, err := s.reads.ScreenRows(ctx)
	if err != nil {
		return nil, err
	}
	types, err := s.reads.Types(ctx)
	if err != nil {
		return nil, err
	}
	custom, err := s.custom(ctx)
	if err != nil {
		return nil, err
	}
	sets := map[string]issue.ProjectTypes{}
	for _, p := range projects {
		if sets[p], err = s.reads.ProjectTypes(ctx, p); err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(slices.Clone(fields), func(f string) bool {
		i := slices.IndexFunc(custom, func(d issue.FieldDef) bool { return d.Key == f })
		return i < 0 || !slices.ContainsFunc(projects, func(p string) bool {
			return slices.ContainsFunc(sets[p].Filter(types), func(typ issue.TaskType) bool { return !issue.FieldOff(rows, custom[i], p, typ.Key) })
		})
	}), nil
}

// People are those a user field of the project may name.
func (s *FieldService) People(ctx context.Context, project string) ([]issue.FieldPerson, error) {
	if !s.acl.CanSee(ctx, project) {
		return nil, nil
	}
	all, err := s.reads.FieldPeople(ctx, project)
	return slices.DeleteFunc(all, func(p issue.FieldPerson) bool { return p.Disabled }), err
}

// SetScreen needs the administer right of the project, for any project an administrator of the board.
func (s *FieldService) SetScreen(ctx context.Context, in ScreenInputDTO) (*ScreenDTO, error) {
	p, typ, err := s.scope(ctx, in.Project, in.Type)
	if err != nil {
		return nil, err
	}
	project := ""
	if p == nil {
		err = s.requireAdmin(ctx)
	} else {
		project = p.Key
		err = s.projects.requireAdminister(ctx, project)
	}
	if err != nil {
		return nil, err
	}
	if p != nil && p.Mode == "simple" {
		return nil, issue.ErrSimpleScreen(project)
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
	custom, err := s.custom(ctx)
	if err != nil {
		return nil, nil, err
	}
	screen := issue.ResolveScreen(rows, custom, project, typ)
	reached := len(rows) > 0 && !slices.Contains(rows[0].Simple, project)
	if !reached && !slices.ContainsFunc(custom, func(d issue.FieldDef) bool { return !d.Archived }) {
		return nil, screen, nil
	}
	return screen.Shown(), screen, nil
}
