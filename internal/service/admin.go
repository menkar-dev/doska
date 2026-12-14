package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Настройки доски: сценарии — в internal/issue, здесь они гонятся над хранилищем и после записи читается
// то, что увидит вызывающий.

func (s *Service) CreateLabel(ctx context.Context, in store.LabelInput) (*store.Label, error) {
	key, err := issue.CreateLabel(ctx, s.st.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.st.Label(ctx, key)
}

func (s *Service) UpdateLabel(ctx context.Context, key string, in store.LabelInput) (*store.Label, error) {
	if err := issue.UpdateLabel(ctx, s.st.AdminRepo(), key, in); err != nil {
		return nil, err
	}
	return s.st.Label(ctx, key)
}

func (s *Service) MergeLabel(ctx context.Context, from, into, author string) (*store.Label, error) {
	skipped, err := issue.MergeLabel(ctx, s.st.AdminRepo(), from, into, author)
	if err != nil {
		return nil, err
	}
	l, err := s.st.Label(ctx, into)
	if l != nil {
		l.Skipped = skipped
	}
	return l, err
}

func (s *Service) DeleteLabel(ctx context.Context, key string, confirm int, author string) (skipped int, err error) {
	return issue.DeleteLabel(ctx, s.st.AdminRepo(), key, confirm, author)
}

// Audit — журнал настроек; читает только администратор.
func (s *Service) Audit(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.st.Audit(ctx, limit)
}

// AuditPage — страница журнала настроек по id; читает только администратор.
func (s *Service) AuditPage(ctx context.Context, after int64, asc bool, limit int, total *int) ([]store.AuditEntry, bool, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, false, err
	}
	return s.st.AuditPage(ctx, after, asc, limit, total)
}
