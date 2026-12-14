package service

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Сервис версий на фейках портов: ни базы, ни store.

type fakeVerRepo struct {
	issue.VersionRepo
	list []*issue.Version
}

func (r *fakeVerRepo) Version(_ context.Context, id int64) (*issue.Version, bool, error) {
	for _, v := range r.list {
		if v.ID == id {
			c := *v
			return &c, true, nil
		}
	}
	return nil, false, nil
}

func (r *fakeVerRepo) Versions(_ context.Context, project string, released bool) ([]*issue.Version, error) {
	out := []*issue.Version{}
	for _, v := range r.list {
		if v.Project == project && (released || v.Status == "unreleased") {
			c := *v
			out = append(out, &c)
		}
	}
	return out, nil
}

func (r *fakeVerRepo) UnreleasedVersions(_ context.Context, project string, except int64) ([]*issue.Version, error) {
	out := []*issue.Version{}
	for _, v := range r.list {
		if v.Project == project && v.Status == "unreleased" && v.ID != except {
			c := *v
			out = append(out, &c)
		}
	}
	return out, nil
}

type fakeProjects struct{ known map[string]bool }

func (p fakeProjects) ProjectState(_ context.Context, key string) (bool, bool, error) {
	return false, p.known[key], nil
}
func (fakeProjects) OpenProjectKeys(context.Context) ([]string, error) { return nil, nil }

type fakeTasks struct{ got store.Filter }

func (t *fakeTasks) List(_ context.Context, f store.Filter) ([]*store.Task, error) {
	t.got = f
	return nil, nil
}

func newVerSvc(admin bool) (*VersionService, *fakeUnits, *fakeTasks) {
	r := &fakeVerRepo{list: []*issue.Version{
		{ID: 1, Project: "a", Name: "1.0", Status: "unreleased", ReleaseDate: "2000-01-01"},
		{ID: 2, Project: "a", Name: "1.1", Status: "unreleased", ReleaseDate: "2999-01-01"},
		{ID: 3, Project: "a", Name: "0.9", Status: "released", ReleaseDate: "1999-01-01"},
		{ID: 4, Project: "hid", Name: "x", Status: "unreleased"},
	}}
	u, tk := &fakeUnits{}, &fakeTasks{}
	acl := fakeAccess{admin: admin, visible: map[string]bool{"a": true}}
	return NewVersionService(r, u, fakeProjects{known: map[string]bool{"a": true, "hid": true}}, tk, acl, func() string { return "2026-12-14" }), u, tk
}

func TestVersionServiceOverdueIsComputedHere(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newVerSvc(false)
	vs, err := s.List(ctx, "a", true)
	if err != nil || len(vs) != 3 {
		t.Fatalf("список: %v %v", vs, err)
	}
	if !vs[0].Overdue || vs[1].Overdue || vs[2].Overdue {
		t.Errorf("просрочена только невыпущенная 1.0: %+v %+v %+v", vs[0], vs[1], vs[2])
	}
	if v, err := s.Get(ctx, 1); err != nil || !v.Overdue {
		t.Errorf("Get: %+v %v", v, err)
	}
}

func TestVersionServiceVisibility(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newVerSvc(false)
	if _, err := s.Get(ctx, 4); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("версия невидимого проекта: %v", err)
	}
	if _, err := s.Get(ctx, 99); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет версии: %v", err)
	}
	for _, p := range []string{"hid", "nope"} {
		if _, err := s.List(ctx, p, true); !errors.Is(err, i18n.ErrNotFound) {
			t.Errorf("проект %q: %v", p, err)
		}
	}
}

func TestVersionServiceReleaseTargets(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newVerSvc(false)
	ts, err := s.ReleaseTargets(ctx, 1)
	if err != nil || len(ts) != 1 || ts[0].ID != 2 {
		t.Errorf("цели 1.0: %+v %v", ts, err)
	}
	if ts, err = s.ReleaseTargets(ctx, 3); err != nil || len(ts) != 0 {
		t.Errorf("у выпущенной целей нет: %+v %v", ts, err)
	}
}

func TestVersionServiceTasksFilter(t *testing.T) {
	s, _, tk := newVerSvc(false)
	if _, err := s.Tasks(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if tk.got.FixVersion != "7" || !tk.got.IncludeArchived || tk.got.Sort != "rank" {
		t.Errorf("фильтр состава версии: %+v", tk.got)
	}
}

func TestVersionServiceWritesRequireAdmin(t *testing.T) {
	ctx := context.Background()
	s, u, _ := newVerSvc(false)
	name := "2.0"
	_, err1 := s.Create(ctx, "a", VersionInputDTO{Name: &name})
	_, err2 := s.Update(ctx, 1, VersionInputDTO{Name: &name})
	_, err3 := s.Release(ctx, 1, ReleaseInputDTO{})
	_, err4 := s.Unrelease(ctx, 3, "t")
	err5 := s.Delete(ctx, 1, 0, "t")
	for i, err := range []error{err1, err2, err3, err4, err5} {
		if !errors.Is(err, i18n.ErrForbidden) {
			t.Errorf("запись %d: не-админу отказ, а не %v", i, err)
		}
	}
	if u.writes != 0 {
		t.Errorf("до единицы работы отказ не дошёл бы: %d записей", u.writes)
	}
}

func TestVersionServiceWritesReachUnitOfWork(t *testing.T) {
	ctx := context.Background()
	s, u, _ := newVerSvc(true)
	name := "2.0"
	if _, err := s.Create(ctx, "a", VersionInputDTO{Name: &name}); !errors.Is(err, errWrote) {
		t.Errorf("создание идёт в транзакцию: %v", err)
	}
	if err := s.Delete(ctx, 1, 0, "t"); !errors.Is(err, errWrote) {
		t.Errorf("удаление идёт в транзакцию: %v", err)
	}
	// Ошибка валидации приходит до транзакции.
	bad := "12"
	if _, err := s.Create(ctx, "a", VersionInputDTO{Name: &bad}); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("имя из цифр: %v", err)
	}
	if u.writes != 2 {
		t.Errorf("записей: %d", u.writes)
	}
}
