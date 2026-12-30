package service

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type fakeProjRepo struct {
	issue.ProjectRepo
	list []*issue.Project
}

func (r *fakeProjRepo) Projects(_ context.Context, archived bool) ([]*issue.Project, error) {
	var out []*issue.Project
	for _, p := range r.list {
		if archived || !p.Archived {
			out = append(out, p)
		}
	}
	return out, nil
}
func (r *fakeProjRepo) Project(_ context.Context, k string) (*issue.Project, bool, error) {
	for _, p := range r.list {
		if p.Key == k {
			return p, true, nil
		}
	}
	return nil, false, nil
}
func (r *fakeProjRepo) ProjectExists(ctx context.Context, k string) (bool, error) {
	_, ok, err := r.Project(ctx, k)
	return ok, err
}
func (r *fakeProjRepo) BoardColumns(context.Context, string) ([]issue.BoardColumn, error) {
	return nil, nil
}
func (r *fakeProjRepo) BoardRecs(context.Context) (map[string]issue.BoardRec, error) {
	off := false
	return map[string]issue.BoardRec{"a": {ShowBacklog: &off}}, nil
}

func newProjSvc(admin bool) (*ProjectService, *fakeUnits) {
	r := &fakeProjRepo{list: []*issue.Project{{Key: "a", Name: "A"}, {Key: "b", Name: "B"}, {Key: "old", Archived: true}}}
	u := &fakeUnits{}
	return NewProjectService(r, u, fakeAccess{admin: admin, visible: map[string]bool{"b": true, "old": true}}), u
}

func TestProjectServiceVisibility(t *testing.T) {
	ctx := context.Background()
	s, _ := newProjSvc(false)
	l, err := s.List(ctx, false)
	if err != nil || len(l) != 1 || l[0].Key != "b" {
		t.Fatalf("видимые живые: %v, %v", l, err)
	}
	if l, _ = s.List(ctx, true); len(l) != 2 {
		t.Errorf("с архивными: %v", l)
	}
	if _, err := s.Get(ctx, "a"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("скрытый проект — NotFound: %v", err)
	}
	if _, err := s.BoardSettings(ctx, "a"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("настройки скрытого — NotFound: %v", err)
	}
	if c, err := s.BoardSettings(ctx, "b"); err != nil || !c.ShowBacklog {
		t.Errorf("умолчание — панель включена: %+v, %v", c, err)
	}
}

func TestProjectServiceWritesRequireAdmin(t *testing.T) {
	ctx := context.Background()
	s, u := newProjSvc(false)
	_, err1 := s.Create(ctx, ProjectInputDTO{Key: "n"})
	_, err2 := s.Update(ctx, "b", ProjectInputDTO{})
	_, err3 := s.Archive(ctx, "b", true, "t")
	_, err4 := s.Unarchive(ctx, "old", "t")
	err5 := s.Delete(ctx, "b", 0, "t")
	_, err6 := s.SetChecklists(ctx, "b", map[string]ChecklistCfgDTO{}, "t")
	on := true
	_, err7 := s.SetBoardSettings(ctx, "b", &on, nil, nil, "t")
	for i, err := range []error{err1, err2, err3, err4, err5, err6, err7} {
		if !errors.Is(err, i18n.ErrForbidden) {
			t.Errorf("запись %d не-админом: %v", i+1, err)
		}
	}
	if u.writes != 0 {
		t.Errorf("до единицы работы запись не дошла бы: %d", u.writes)
	}
	a, au := newProjSvc(true)
	if _, err := a.Archive(ctx, "b", true, "t"); !errors.Is(err, errWrote) || au.writes != 1 {
		t.Errorf("админ доходит до записи: %v, %d", err, au.writes)
	}
}
