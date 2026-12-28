//go:build !prod

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

type AuditEntry = issue.AuditEntry

func (s *Store) Audit(ctx context.Context, limit int) ([]AuditEntry, error) {
	return issue.RecentAudit(ctx, s.AuditRepo(), limit)
}
