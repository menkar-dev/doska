package issue

import (
	"context"
	"testing"
)

// memAudit — журнал в памяти по возрастанию id: правила страницы проверяются без базы.
type memAudit struct {
	AuditRepo
	n int
}

func (r memAudit) AuditCount(context.Context) (int, error) { return r.n, nil }

func (r memAudit) AuditEntries(_ context.Context, after int64, asc bool, limit int) ([]AuditEntry, error) {
	var out []AuditEntry
	for i := 1; i <= r.n && len(out) < limit; i++ {
		id := int64(i)
		if !asc {
			id = int64(r.n - i + 1)
		}
		if after != 0 && ((asc && id <= after) || (!asc && id >= after)) {
			continue
		}
		out = append(out, AuditEntry{ID: id})
	}
	return out, nil
}

func TestReadAuditMarksMore(t *testing.T) {
	ctx := context.Background()
	p, err := ReadAudit(ctx, memAudit{n: 5}, AuditQuery{Limit: 3, WithTotal: true})
	if err != nil || len(p.Entries) != 3 || !p.More || p.Total != 5 || p.Entries[0].ID != 5 {
		t.Fatalf("первая страница: %+v %v", p, err)
	}
	p, _ = ReadAudit(ctx, memAudit{n: 5}, AuditQuery{After: 3, Limit: 3})
	if len(p.Entries) != 2 || p.More || p.Total != 0 || p.Entries[0].ID != 2 {
		t.Errorf("хвост по убыванию, без числа: %+v", p)
	}
	p, _ = ReadAudit(ctx, memAudit{n: 3}, AuditQuery{Asc: true, Limit: 3})
	if len(p.Entries) != 3 || p.More || p.Entries[0].ID != 1 {
		t.Errorf("ровно limit — больше нет: %+v", p)
	}
}

func TestRecentAuditDefaultLimit(t *testing.T) {
	es, err := RecentAudit(context.Background(), memAudit{n: 80}, 0)
	if err != nil || len(es) != DefaultAuditLimit {
		t.Errorf("по умолчанию %d: %d %v", DefaultAuditLimit, len(es), err)
	}
	if es, _ = RecentAudit(context.Background(), memAudit{n: 80}, 7); len(es) != 7 {
		t.Errorf("limit 7: %d", len(es))
	}
}
