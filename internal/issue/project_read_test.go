package issue

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

type projRepo struct {
	ProjectRepo
	byKey map[string]*Project
	recs  map[string]BoardRec
}

func (r projRepo) Projects(context.Context, bool) ([]*Project, error) { return nil, nil }
func (r projRepo) Project(_ context.Context, k string) (*Project, bool, error) {
	p := r.byKey[k]
	return p, p != nil, nil
}
func (r projRepo) ProjectExists(_ context.Context, k string) (bool, error) {
	return r.byKey[k] != nil, nil
}
func (r projRepo) BoardRecs(context.Context) (map[string]BoardRec, error)      { return r.recs, nil }
func (r projRepo) BoardColumns(context.Context, string) ([]BoardColumn, error) { return nil, nil }
func (r projRepo) ChecklistViews(_ context.Context, p string) (map[string]ChecklistView, error) {
	return map[string]ChecklistView{"cf_dod": {Name: p}}, nil
}

func newProjRepo() projRepo {
	return projRepo{
		byKey: map[string]*Project{"a": {Key: "a"}, "b": {Key: "b"}},
		recs:  map[string]BoardRec{"a": {ShowBacklog: bp(false), CollapseGroups: bp(true)}},
	}
}

func bp[T any](v T) *T { return &v }

func TestLoadProjectNotFound(t *testing.T) {
	r := newProjRepo()
	if p, err := LoadProject(context.Background(), r, "a"); err != nil || p.Key != "a" {
		t.Fatalf("есть проект: %v, %v", p, err)
	}
	if _, err := LoadProject(context.Background(), r, "x"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет проекта — NotFound: %v", err)
	}
}

func TestHiddenProjectAnswersAsMissing(t *testing.T) {
	r, only := newProjRepo(), func(k string) bool { return k == "b" }
	ctx := context.Background()
	if _, err := LoadVisibleProject(ctx, r, "a", only); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("скрытый проект: %v", err)
	}
	if _, err := LoadVisibleProject(ctx, r, "b", only); err != nil {
		t.Errorf("видимый проект: %v", err)
	}
	if _, err := BoardSettingsOf(ctx, r, "a", only); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("настройки скрытого: %v", err)
	}
	if _, err := ChecklistsOf(ctx, r, "", only); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("пустой ключ — NotFound: %v", err)
	}
	got := VisibleProjects([]*Project{{Key: "a"}, {Key: "b"}}, only)
	if len(got) != 1 || got[0].Key != "b" {
		t.Errorf("видимые: %v", got)
	}
}

func TestBoardDefaultsAndSettings(t *testing.T) {
	r, all := newProjRepo(), func(string) bool { return true }
	ctx := context.Background()
	if c, err := BoardSettingsOf(ctx, r, "b", all); err != nil || !c.ShowBacklog || c.CollapseGroups {
		t.Errorf("умолчания: %+v, %v", c, err)
	}
	if c, _ := BoardSettingsOf(ctx, r, "a", all); c.ShowBacklog || !c.CollapseGroups {
		t.Errorf("заданная настройка: %+v", c)
	}
}

func TestBacklogShownAndGroupsCollapsed(t *testing.T) {
	recs := newProjRepo().recs
	if BacklogShown(recs, "a", nil) || !BacklogShown(recs, "b", nil) {
		t.Error("один проект — по его настройке")
	}
	if !BacklogShown(recs, "", []string{"a", "b"}) || BacklogShown(recs, "", []string{"a"}) {
		t.Error("без проекта — если включена хотя бы у одного из видимых")
	}
	if !BacklogShown(recs, "", nil) {
		t.Error("видимых нет — панель показана")
	}
	if !GroupsCollapsed(recs, "a", nil) || GroupsCollapsed(recs, "b", nil) {
		t.Error("один проект — по его настройке")
	}
	if GroupsCollapsed(recs, "", []string{"a", "b"}) || !GroupsCollapsed(recs, "", []string{"a"}) || GroupsCollapsed(recs, "", nil) {
		t.Error("без проекта — только если свёрнуты у всех видимых, и видимые есть")
	}
}
