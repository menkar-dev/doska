package issue

import (
	"context"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения фильтров: ссылка «номер или имя», отказ «нет такого».

// LoadFilter — фильтр по номеру (можно с «#») или по имени без учёта регистра; нет такого — NotFound со списком имён.
func LoadFilter(ctx context.Context, r FilterRepo, ref string) (*SavedFilter, error) {
	ref = strings.TrimSpace(ref)
	var f *SavedFilter
	var found bool
	var err error
	if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		f, found, err = r.Filter(ctx, n)
	} else {
		f, found, err = r.FilterByName(ctx, ref)
	}
	if err != nil {
		return nil, err
	}
	if !found {
		names, err := r.FilterNames(ctx)
		if err != nil {
			return nil, err
		}
		return nil, i18n.NotFound("err.nf.filter_existing", ref, OptStr(strings.Join(names, ", ")))
	}
	return f, nil
}

// FilterNamed — фильтр строго по имени: имя «12» — это имя, а не фильтр №12; found == false — такого нет.
func FilterNamed(ctx context.Context, r FilterRepo, name string) (*SavedFilter, bool, error) {
	return r.FilterByName(ctx, strings.TrimSpace(name))
}
