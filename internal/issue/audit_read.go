package issue

import "context"

// DefaultAuditLimit — сколько записей отдаёт журнал, если число не задано.
const DefaultAuditLimit = 50

// ReadAudit — страница журнала: лишняя запись сверх limit говорит, что есть ещё.
func ReadAudit(ctx context.Context, r AuditRepo, q AuditQuery) (AuditPage, error) {
	var p AuditPage
	if q.WithTotal {
		n, err := r.AuditCount(ctx)
		if err != nil {
			return AuditPage{}, err
		}
		p.Total = n
	}
	es, err := r.AuditEntries(ctx, q.After, q.Asc, q.Limit+1)
	if err != nil {
		return AuditPage{}, err
	}
	if p.More = len(es) > q.Limit; p.More {
		es = es[:q.Limit]
	}
	p.Entries = es
	return p, nil
}

// RecentAudit — последние записи, новые первыми; limit <= 0 — DefaultAuditLimit.
func RecentAudit(ctx context.Context, r AuditRepo, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = DefaultAuditLimit
	}
	p, err := ReadAudit(ctx, r, AuditQuery{Limit: limit})
	return p.Entries, err
}
