package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

type AuditRepo interface {
	// after 0: from the start.
	AuditEntries(ctx context.Context, after int64, asc bool, limit int) ([]AuditEntry, error)
	AuditCount(ctx context.Context) (int, error)
}

type AuditTx interface {
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}
