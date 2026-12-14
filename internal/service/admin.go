package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/store"
)

// Настройки доски: сценарии — в internal/issue, здесь они гонятся над хранилищем и после записи читается
// то, что увидит вызывающий.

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
