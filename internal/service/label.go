package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

type LabelService struct {
	repo  issue.LabelRepo
	units issue.AdminRepo
	acl   Access
}

func NewLabelService(repo issue.LabelRepo, units issue.AdminRepo, acl Access) *LabelService {
	return &LabelService{repo: repo, units: units, acl: acl}
}

func (s *Service) Labels() *LabelService { return s.labels }

func (s *LabelService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

func (s *LabelService) List(ctx context.Context) ([]*LabelDTO, error) {
	ls, err := s.repo.Labels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*LabelDTO, len(ls))
	for i, l := range ls {
		out[i] = labelDTO(l)
	}
	return out, nil
}

func (s *LabelService) Get(ctx context.Context, key string) (*LabelDTO, error) {
	l, err := issue.LoadLabel(ctx, s.repo, key)
	if err != nil {
		return nil, err
	}
	return labelDTO(l), nil
}

func (s *LabelService) Create(ctx context.Context, in LabelInputDTO) (*LabelDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	key, err := issue.CreateLabel(ctx, s.units, in.model())
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, key)
}

func (s *LabelService) Update(ctx context.Context, key string, in LabelInputDTO) (*LabelDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := issue.UpdateLabel(ctx, s.units, key, in.model()); err != nil {
		return nil, err
	}
	return s.Get(ctx, key)
}

// Merge вливает from в into; наружу — метка into и сколько задач архивных проектов слияние не тронуло.
func (s *LabelService) Merge(ctx context.Context, from, into, author string) (*LabelDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	skipped, err := issue.MergeLabel(ctx, s.units, from, into, author)
	if err != nil {
		return nil, err
	}
	l, err := s.Get(ctx, into)
	if l != nil {
		l.Skipped = skipped
	}
	return l, err
}

// Delete снимает метку с задач (confirm — их число) и удаляет её; skipped — задачи архивных проектов.
func (s *LabelService) Delete(ctx context.Context, key string, confirm int, author string) (skipped int, err error) {
	if err := s.requireAdmin(ctx); err != nil {
		return 0, err
	}
	return issue.DeleteLabel(ctx, s.units, key, confirm, author)
}
