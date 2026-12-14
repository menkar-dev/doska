package store

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Поиск задач по JQL и сохранённому фильтру. Хранение самих фильтров — filter_repo.go, правила — issue/filter_*.go;
// запуск запроса по задачам остаётся здесь до переноса домена задач.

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
	JQL    string             `json:"jql"`
	Filter *issue.SavedFilter `json:"filter,omitempty"`
	Tasks  []*Task            `json:"tasks"`
	Count  int                `json:"count"`  // сколько вернулось
	Points int                `json:"points"` // SP вернувшихся
	// Truncated — нашлось больше лимита; Total — сколько всего.
	Truncated bool `json:"truncated,omitempty"`
	Total     int  `json:"total"`
}

// SearchMax — потолок выдачи поиска; больше — Truncated и Total.
const SearchMax = 1000

// Search выполняет запрос. Закрытые задачи не прячутся (запрос сам решает,
// нужны ли они); задачи проектов в архиве — только с ArchivedProjects или
// если запрос называет проект.
func (s *Store) Search(ctx context.Context, in SearchInput) (*SearchResult, error) {
	res := &SearchResult{JQL: strings.TrimSpace(in.JQL)}
	if strings.TrimSpace(in.Filter) != "" {
		f, err := issue.LoadFilter(ctx, s.FilterRepo(), in.Filter)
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
func (s *Store) FilterCounts(ctx context.Context, fs []*issue.SavedFilter, archivedProjects bool) map[int64]int {
	out := make(map[int64]int, len(fs))
	for _, f := range fs {
		var n int
		if _, err := s.List(ctx, Filter{JQL: f.JQL, IncludeArchived: true, ArchivedProject: archivedProjects, CountInto: &n}); err == nil {
			out[f.ID] = n
		}
	}
	return out
}
