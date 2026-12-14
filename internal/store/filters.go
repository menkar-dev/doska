package store

import (
	"context"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Сохранённые фильтры — именованные запросы JQL (jql.go). Правят и удаляют:
// владелец в интерфейсе — любой фильтр; по токену — только свой (тот же author) и
// никогда — фильтр владельца. Имена агентов под одним токеном не проверяются: это
// защита от ошибки, не от умысла.

// Типы сценариев фильтров живут в internal/issue; здесь — те же имена для адаптеров и тестов.
type (
	SavedFilter = issue.SavedFilter
	FilterInput = issue.FilterInput
)

func scanFilters(ctx context.Context, q Querier, where string, args ...any) ([]*SavedFilter, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, jql, author, created_at, updated_at FROM saved_filters WHERE `+where+` ORDER BY name_key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SavedFilter{}
	for rows.Next() {
		var f SavedFilter
		if err := rows.Scan(&f.ID, &f.Name, &f.JQL, &f.Author, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &f)
	}
	return out, rows.Err()
}

func (s *Store) Filters(ctx context.Context) ([]*SavedFilter, error) {
	return scanFilters(ctx, s.DB, "true")
}

// FilterByRef — фильтр по номеру или имени (без учёта регистра).
func (s *Store) FilterByRef(ctx context.Context, ref string) (*SavedFilter, error) {
	return filterByRef(ctx, s.DB, ref)
}

func filterByRef(ctx context.Context, q Querier, ref string) (*SavedFilter, error) {
	ref = strings.TrimSpace(ref)
	var fs []*SavedFilter
	var err error
	if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		fs, err = scanFilters(ctx, q, "id = ?", n)
	} else {
		fs, err = scanFilters(ctx, q, "name_key = ?", strings.ToLower(ref))
	}
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 {
		names, _ := StringList(ctx, q, `SELECT name FROM saved_filters ORDER BY name_key`)
		return nil, i18n.NotFound("err.nf.filter_existing", ref, OptStr(strings.Join(names, ", ")))
	}
	return fs[0], nil
}

// SearchInput — поиск: запрос или сохранённый фильтр.
type SearchInput struct {
	JQL              string
	Filter           string // номер или имя сохранённого фильтра
	ArchivedProjects bool
	Limit            int
	// All — отдать всё найденное без потолка SearchMax: постраничный REST листает сам.
	All bool
}

// SearchResult — найденное и сам выполненный запрос.
type SearchResult struct {
	JQL    string       `json:"jql"`
	Filter *SavedFilter `json:"filter,omitempty"`
	Tasks  []*Task      `json:"tasks"`
	Count  int          `json:"count"`  // сколько вернулось
	Points int          `json:"points"` // SP вернувшихся
	// Truncated — нашлось больше лимита; Total — сколько всего.
	Truncated bool `json:"truncated,omitempty"`
	Total     int  `json:"total"`
}

// SearchMax — потолок выдачи поиска; больше — Truncated и Total.
const SearchMax = 1000

// FilterByName — фильтр строго по имени (без учёта регистра), не по номеру:
// имя «12» — это имя, а не фильтр №12.
func (s *Store) FilterByName(ctx context.Context, name string) (*SavedFilter, error) {
	fs, err := scanFilters(ctx, s.DB, "name_key = ?", strings.ToLower(strings.TrimSpace(name)))
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 {
		return nil, i18n.NotFound("err.nf.filter", name)
	}
	return fs[0], nil
}

// Search выполняет запрос. Закрытые задачи не прячутся (запрос сам решает,
// нужны ли они); задачи проектов в архиве — только с ArchivedProjects или
// если запрос называет проект.
func (s *Store) Search(ctx context.Context, in SearchInput) (*SearchResult, error) {
	res := &SearchResult{JQL: strings.TrimSpace(in.JQL)}
	if strings.TrimSpace(in.Filter) != "" {
		f, err := s.FilterByRef(ctx, in.Filter)
		if err != nil {
			return nil, err
		}
		res.Filter, res.JQL = f, f.JQL
	}
	if res.JQL == "" {
		return nil, i18n.Invalid("err.filter.empty_query_example")
	}
	if in.All {
		ts, err := s.List(ctx, Filter{JQL: res.JQL, IncludeArchived: true, ArchivedProject: in.ArchivedProjects})
		if err != nil {
			return nil, err
		}
		res.Tasks, res.Count, res.Total = ts, len(ts), len(ts)
		for _, t := range ts {
			if t.Points != nil {
				res.Points += *t.Points
			}
		}
		return res, nil
	}
	if in.Limit <= 0 || in.Limit > SearchMax {
		in.Limit = SearchMax
	}
	f := Filter{JQL: res.JQL, IncludeArchived: true, ArchivedProject: in.ArchivedProjects, Limit: in.Limit + 1}
	ts, err := s.List(ctx, f)
	if err != nil {
		return nil, err
	}
	res.Total = len(ts)
	if len(ts) > in.Limit {
		// Обрезано: молча — нельзя, отдаём и честный итог.
		ts, res.Truncated = ts[:in.Limit], true
		f.Limit, f.CountInto = 0, &res.Total
		if _, err := s.List(ctx, f); err != nil {
			return nil, err
		}
	}
	res.Tasks, res.Count = ts, len(ts)
	for _, t := range ts {
		if t.Points != nil {
			res.Points += *t.Points
		}
	}
	return res, nil
}

// FilterCounts — сколько задач находит каждый фильтр. Не выполнившийся фильтр в карту не
// попадает: панель покажет его без числа.
func (s *Store) FilterCounts(ctx context.Context, fs []*SavedFilter, archivedProjects bool) map[int64]int {
	out := make(map[int64]int, len(fs))
	for _, f := range fs {
		var n int
		if _, err := s.List(ctx, Filter{JQL: f.JQL, IncludeArchived: true, ArchivedProject: archivedProjects, CountInto: &n}); err == nil {
			out[f.ID] = n
		}
	}
	return out
}
