package issue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// memVersions — репозиторий версий в памяти: правила проверяются без базы.
type memVersions struct {
	VersionRepo
	list []*Version
}

func (m memVersions) find(id int64) *Version {
	for _, v := range m.list {
		if v.ID == id {
			return v
		}
	}
	return nil
}

func (m memVersions) Version(_ context.Context, id int64) (*Version, bool, error) {
	v := m.find(id)
	return v, v != nil, nil
}

func (m memVersions) VersionByNumber(_ context.Context, id int64) (string, bool, error) {
	if v := m.find(id); v != nil {
		return v.Project, true, nil
	}
	return "", false, nil
}

func (m memVersions) VersionByName(_ context.Context, project, name string) (int64, bool, error) {
	for _, v := range m.list {
		if v.Project == project && v.Name == name {
			return v.ID, true, nil
		}
	}
	return 0, false, nil
}

func (m memVersions) OpenVersionNames(_ context.Context, project string) ([]string, error) {
	var out []string
	for _, v := range m.list {
		if v.Project == project && v.Status == "unreleased" {
			out = append(out, v.Name)
		}
	}
	return out, nil
}

func (m memVersions) VersionHead(_ context.Context, id int64) (string, string, error) {
	if v := m.find(id); v != nil {
		return v.Name, v.Status, nil
	}
	return "", "", errNoVersion
}

func TestLoadVersionNotFound(t *testing.T) {
	ctx := context.Background()
	m := memVersions{list: []*Version{{ID: 1, Name: "1.0"}}}
	if v, err := LoadVersion(ctx, m, 1); err != nil || v.Name != "1.0" {
		t.Fatalf("есть версия: %v %v", v, err)
	}
	if _, err := LoadVersion(ctx, m, 9); !errors.Is(err, i18n.ErrNotFound) {
		t.Fatalf("нет версии: ждали NotFound, получили %v", err)
	}
}

func TestResolveVersionByNumberAndName(t *testing.T) {
	ctx := context.Background()
	m := memVersions{list: []*Version{
		{ID: 1, Project: "A", Name: "1.0", Status: "unreleased"},
		{ID: 2, Project: "B", Name: "2.0", Status: "unreleased"},
	}}
	for _, ref := range []string{"1.0", "1", "#1"} {
		if id, err := ResolveVersion(ctx, m, "A", ref); err != nil || id == nil || *id != 1 {
			t.Errorf("%q: %v %v", ref, id, err)
		}
	}
	for _, ref := range []string{"", "0", "none", "-"} {
		if id, err := ResolveVersion(ctx, m, "A", ref); err != nil || id != nil {
			t.Errorf("%q без версии: %v %v", ref, id, err)
		}
	}
	if _, err := ResolveVersion(ctx, m, "A", "2"); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("версия чужого проекта: %v", err)
	}
	_, err := ResolveVersion(ctx, m, "A", "9.9")
	if !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "1.0") {
		t.Errorf("нет версии: отказ со списком невыпущенных, получили %v", err)
	}
}

func TestOpenVersionRefusesReleased(t *testing.T) {
	ctx := context.Background()
	m := memVersions{list: []*Version{
		{ID: 1, Name: "1.0", Status: "unreleased"},
		{ID: 2, Name: "0.9", Status: "released"},
	}}
	one, two, nine := int64(1), int64(2), int64(9)
	if err := OpenVersion(ctx, m, nil); err != nil {
		t.Errorf("без версии: %v", err)
	}
	if err := OpenVersion(ctx, m, &one); err != nil {
		t.Errorf("невыпущенная: %v", err)
	}
	if err := OpenVersion(ctx, m, &two); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("выпущенная: %v", err)
	}
	if err := OpenVersion(ctx, m, &nine); !errors.Is(err, errNoVersion) {
		t.Errorf("нет версии: %v", err)
	}
}

func TestVersionModelDerivations(t *testing.T) {
	v := &Version{Status: "unreleased", ReleaseDate: "2026-12-10", Points: 8, DonePoints: 2, Tasks: 4, Done: 1}
	if v.Percent() != 25 {
		t.Errorf("по SP: %d", v.Percent())
	}
	v.Points = 0
	if v.Percent() != 25 { // без оценок — по задачам
		t.Errorf("по задачам: %d", v.Percent())
	}
	v.MarkOverdue("2026-12-11")
	if !v.Overdue {
		t.Error("дата прошла — просрочена")
	}
	v.MarkOverdue("2026-12-10")
	if v.Overdue {
		t.Error("в день выпуска ещё не просрочена")
	}
	v.Status = "released"
	v.MarkOverdue("2027-01-01")
	if v.Overdue {
		t.Error("выпущенная не просрочена")
	}
}

type memProjects struct{ known map[string]bool }

func (m memProjects) ProjectState(_ context.Context, key string) (bool, bool, error) {
	return false, m.known[key], nil
}
func (m memProjects) OpenProjectKeys(context.Context) ([]string, error) { return nil, nil }

func (m memVersions) Versions(_ context.Context, project string, released bool) ([]*Version, error) {
	var out []*Version
	for _, v := range m.list {
		if v.Project == project && (released || v.Status == "unreleased") {
			out = append(out, v)
		}
	}
	return out, nil
}

func TestVisibleVersionAndProjectList(t *testing.T) {
	ctx := context.Background()
	m := memVersions{list: []*Version{
		{ID: 1, Project: "a", Name: "1.0", Status: "unreleased"},
		{ID: 2, Project: "a", Name: "0.9", Status: "released"},
		{ID: 3, Project: "hid", Name: "x", Status: "unreleased"},
	}}
	see := func(p string) bool { return p != "hid" }
	if _, err := LoadVisibleVersion(ctx, m, see, 3); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("версия невидимого проекта: %v", err)
	}
	if v, err := LoadVisibleVersion(ctx, m, see, 1); err != nil || v.Name != "1.0" {
		t.Errorf("видимая: %v %v", v, err)
	}
	p := memProjects{known: map[string]bool{"a": true, "hid": true}}
	if vs, err := ProjectVersions(ctx, p, m, see, "a", false); err != nil || len(vs) != 1 {
		t.Errorf("невыпущенные: %v %v", vs, err)
	}
	if vs, err := ProjectVersions(ctx, p, m, see, "a", true); err != nil || len(vs) != 2 {
		t.Errorf("с выпущенными: %v %v", vs, err)
	}
	for _, key := range []string{"nope", "hid"} {
		if _, err := ProjectVersions(ctx, p, m, see, key, true); !errors.Is(err, i18n.ErrNotFound) {
			t.Errorf("проект %q: %v", key, err)
		}
	}
}

func TestReleaseTargetsOrder(t *testing.T) {
	a := &Version{ID: 1, Status: "unreleased", ReleaseDate: "2026-12-10"}
	b := &Version{ID: 2, Status: "unreleased", ReleaseDate: "2026-12-20"}
	c := &Version{ID: 3, Status: "unreleased", ReleaseDate: "2026-12-01"}
	// Сначала ближайшая по дате позже a, затем остальные в порядке выпуска.
	got := ReleaseTargets([]*Version{c, b}, a)
	if len(got) != 2 || got[0].ID != 2 || got[1].ID != 3 {
		t.Errorf("цели: %+v", got)
	}
	if got := ReleaseTargets(nil, a); len(got) != 0 {
		t.Errorf("других нет: %+v", got)
	}
	a.Status = "released"
	if got := ReleaseTargets([]*Version{b}, a); len(got) != 0 {
		t.Errorf("у выпущенной целей нет: %+v", got)
	}
}

var errNoVersion = errors.New("нет строки")
