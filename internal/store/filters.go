package store

import (
	"context"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Поиск задач по JQL и сохранённому фильтру. Хранение самих фильтров — filter_repo.go, правила — issue/filter_*.go;
// запуск запроса по задачам остаётся здесь до переноса домена задач.

// SearchInput — поиск: запрос или сохранённый фильтр.
type SearchInput struct {
	JQL              string
	Filter           *issue.SavedFilter // сохранённый фильтр: ссылку разрешает FilterService; его запрос заменяет JQL
	ArchivedProjects bool
	Limit            int
	// All — отдать всё найденное без потолка SearchMax: постраничный REST листает сам.
	All bool
}

// SearchResult — найденное и сам выполненный запрос.
type SearchResult struct {
	JQL    string             `json:"jql"`
	Filter *issue.SavedFilter `json:"-"`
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
	run := res.JQL // что исполнять: у сохранённого фильтра — его запрос с номерами статусов
	if in.Filter != nil {
		run = in.Filter.JQL
		shown := *in.Filter
		shown.JQL = filterRepo{q: s.DB, dialect: s.Dialect, now: func() time.Time { return s.Now() }}.ShowJQL(ctx, run)
		res.Filter, res.JQL = &shown, shown.JQL
	}
	if run == "" {
		return nil, i18n.Invalid("err.filter.empty_query_example")
	}
	if in.All {
		ts, err := s.List(ctx, Filter{JQL: run, IncludeArchived: true, ArchivedProject: in.ArchivedProjects})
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
	f := Filter{JQL: run, IncludeArchived: true, ArchivedProject: in.ArchivedProjects, Limit: in.Limit + 1}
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

// StoredFilters — все фильтры без проверки видимости (для счётчиков по уже отобранному списку).
func (s *Store) StoredFilters(ctx context.Context) ([]*issue.SavedFilter, error) {
	return filterRepo{q: s.DB, dialect: s.Dialect, now: func() time.Time { return s.Now() }}.Filters(ctx)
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
