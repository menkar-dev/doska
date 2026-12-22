package issue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// fltRepo — хранение фильтров в памяти: правила чтения проверяются без базы.
type fltRepo struct{ fs []*SavedFilter }

func (r fltRepo) Filters(context.Context) ([]*SavedFilter, error) { return r.fs, nil }
func (r fltRepo) Filter(_ context.Context, id int64) (*SavedFilter, bool, error) {
	for _, f := range r.fs {
		if f.ID == id {
			return f, true, nil
		}
	}
	return nil, false, nil
}
func (r fltRepo) FilterByName(_ context.Context, name string) (*SavedFilter, bool, error) {
	for _, f := range r.fs {
		if strings.EqualFold(f.Name, name) {
			return f, true, nil
		}
	}
	return nil, false, nil
}
func (r fltRepo) FilterNames(context.Context) ([]string, error) {
	var out []string
	for _, f := range r.fs {
		out = append(out, f.Name)
	}
	return out, nil
}
func (r fltRepo) StoreJQL(_ context.Context, jql string) (string, error) { return jql, nil }
func (r fltRepo) ShowJQL(_ context.Context, jql string) string           { return jql }

func TestFilterReadRules(t *testing.T) {
	bugs := &SavedFilter{ID: 7, Name: "Баги", JQL: "type = bug"}
	r := fltRepo{fs: []*SavedFilter{bugs, {ID: 12, Name: "12ый"}}}
	ctx := context.Background()

	for _, ref := range []string{"7", "#7", " 7 ", "баги", "БАГИ"} {
		if f, err := LoadFilter(ctx, r, ref); err != nil || f != bugs {
			t.Errorf("ссылка %q: %v, %v", ref, f, err)
		}
	}
	_, err := LoadFilter(ctx, r, "нет")
	if !errors.Is(err, i18n.ErrNotFound) || i18n.ErrKey(err) != "err.nf.filter_existing" {
		t.Fatalf("нет фильтра — NotFound со списком имён: %v", err)
	}
	if _, err := LoadFilter(ctx, r, "99"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет номера — NotFound: %v", err)
	}
	// Имя строго по имени: «12» — не фильтр №12.
	if f, found, err := FilterNamed(ctx, r, " баги "); err != nil || !found || f != bugs {
		t.Errorf("по имени: %v %v %v", f, found, err)
	}
	if _, found, _ := FilterNamed(ctx, r, "7"); found {
		t.Error("имя «7» — это имя, а не фильтр №7")
	}
}
