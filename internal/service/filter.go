package service

import (
	"context"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// JQL over issues still runs in the store.
type FilterCounter interface {
	FilterCounts(ctx context.Context, fs []*issue.SavedFilter, archivedProjects bool) map[int64]int
}

type FilterService struct {
	repo   issue.FilterRepo
	units  issue.AdminRepo
	acl    Access
	counts FilterCounter
}

func NewFilterService(repo issue.FilterRepo, units issue.AdminRepo, acl Access, counts FilterCounter) *FilterService {
	return &FilterService{repo: repo, units: units, acl: acl, counts: counts}
}

func (s *Service) Filters() *FilterService { return s.filters }

func (s *FilterService) List(ctx context.Context) ([]FilterDTO, error) {
	fs, err := s.repo.Filters(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]FilterDTO, len(fs))
	for i, f := range fs {
		out[i] = *s.dto(ctx, f)
	}
	return out, nil
}

func (s *FilterService) Get(ctx context.Context, ref string) (*FilterDTO, error) {
	f, err := issue.LoadFilter(ctx, s.repo, ref)
	if err != nil {
		return nil, err
	}
	return s.dto(ctx, f), nil
}

// Statuses in the query are shown by their current keys.
func (s *FilterService) dto(ctx context.Context, f *issue.SavedFilter) *FilterDTO {
	shown := *f
	shown.JQL = s.repo.ShowJQL(ctx, f.JQL)
	out := FilterOf(&shown)
	out.stored = f.JQL
	return out
}

// An empty reference gives nil.
func (s *FilterService) Resolve(ctx context.Context, ref string) (*issue.SavedFilter, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, nil
	}
	return issue.LoadFilter(ctx, s.repo, ref)
}

// A filter that fails to run is left out of the map.
func (s *FilterService) Counts(ctx context.Context, fs []FilterDTO, archivedProjects bool) map[int64]int {
	ms := make([]*issue.SavedFilter, len(fs))
	for i, f := range fs {
		ms[i] = &issue.SavedFilter{ID: f.ID, JQL: f.stored}
	}
	return s.counts.FilterCounts(ctx, ms, archivedProjects)
}

func (s *FilterService) Create(ctx context.Context, in FilterInputDTO) (*FilterDTO, error) {
	id, err := issue.CreateFilter(ctx, s.units, in.model())
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, strconv.FormatInt(id, 10))
}

// Only an administrator in the UI edits another's filter.
func (s *FilterService) Update(ctx context.Context, id int64, in FilterInputDTO) (*FilterDTO, error) {
	if err := issue.UpdateFilter(ctx, s.units, id, in.model(), s.acl.CanAnyAuthor(ctx)); err != nil {
		return nil, err
	}
	return s.Get(ctx, strconv.FormatInt(id, 10))
}

// A filter of the same name gets its query replaced.
func (s *FilterService) Save(ctx context.Context, name, jql, author string) (*FilterDTO, error) {
	cur, found, err := issue.FilterNamed(ctx, s.repo, name)
	if err != nil {
		return nil, err
	}
	if found {
		return s.Update(ctx, cur.ID, FilterInputDTO{JQL: &jql, Author: author})
	}
	return s.Create(ctx, FilterInputDTO{Name: &name, JQL: &jql, Author: author})
}

// Only an administrator in the UI deletes another's filter.
func (s *FilterService) Delete(ctx context.Context, id int64, author string) error {
	return issue.DeleteFilter(ctx, s.units, id, author, s.acl.CanAnyAuthor(ctx))
}

func (s *FilterService) DeleteByRef(ctx context.Context, ref, author string) (*FilterDTO, error) {
	f, err := s.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if err := s.Delete(ctx, f.ID, author); err != nil {
		return nil, err
	}
	return f, nil
}
