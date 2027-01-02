package store

import (
	"context"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type SearchInput struct {
	JQL              string
	Filter           *issue.SavedFilter // FilterService resolves the reference and its query replaces JQL
	ArchivedProjects bool
	Limit            int
	// All skips the SearchMax cap, for REST that pages on its own.
	All bool
}

type SearchResult struct {
	JQL       string             `json:"jql"`
	Filter    *issue.SavedFilter `json:"-"`
	Tasks     []*Task            `json:"tasks"`
	Count     int                `json:"count"`
	Points    int                `json:"points"`
	Truncated bool               `json:"truncated,omitempty"`
	Total     int                `json:"total"`
}

const SearchMax = 1000

// Archived projects are hidden unless ArchivedProjects is set or the query names the project.
func (s *Store) Search(ctx context.Context, in SearchInput) (*SearchResult, error) {
	res := &SearchResult{JQL: strings.TrimSpace(in.JQL)}
	run := res.JQL // what to run: a saved filter's query has status numbers
	if in.Filter != nil {
		run = in.Filter.JQL
		shown := *in.Filter
		shown.JQL = filterRepo{q: s.DB, now: func() time.Time { return s.Now() }}.ShowJQL(ctx, run)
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
		// Never cut silently: report the full total too.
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
