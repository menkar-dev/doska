package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// AuditService — чтение журнала настроек; читает только администратор.
type AuditService struct {
	repo issue.AuditRepo
	acl  Access
}

func NewAuditService(repo issue.AuditRepo, acl Access) *AuditService {
	return &AuditService{repo: repo, acl: acl}
}

func (s *Service) Audit() *AuditService { return s.audit }

func (s *AuditService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

// Recent — последние записи, новые первыми; limit <= 0 — 50.
func (s *AuditService) Recent(ctx context.Context, limit int) ([]AuditEntryDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	es, err := issue.RecentAudit(ctx, s.repo, limit)
	if err != nil {
		return nil, err
	}
	return auditEntryDTOs(es), nil
}

// Page — страница журнала по id с общим числом записей.
func (s *AuditService) Page(ctx context.Context, after int64, asc bool, limit int) (*AuditPageDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	p, err := issue.ReadAudit(ctx, s.repo, issue.AuditQuery{After: after, Asc: asc, Limit: limit, WithTotal: true})
	if err != nil {
		return nil, err
	}
	return &AuditPageDTO{Entries: auditEntryDTOs(p.Entries), More: p.More, Total: p.Total}, nil
}
