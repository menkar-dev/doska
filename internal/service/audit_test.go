package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Сервис журнала на фейке порта: ни базы, ни store.

type fakeAuditRepo struct {
	issue.AuditRepo
	calls int
}

func (r *fakeAuditRepo) AuditCount(context.Context) (int, error) { r.calls++; return 2, nil }

func (r *fakeAuditRepo) AuditEntries(context.Context, int64, bool, int) ([]issue.AuditEntry, error) {
	r.calls++
	return []issue.AuditEntry{{ID: 2, At: "t2", Author: "a", Subject: "s", Text: "x"}, {ID: 1}}, nil
}

func TestAuditServiceRequiresAdmin(t *testing.T) {
	r := &fakeAuditRepo{}
	s := NewAuditService(r, fakeAccess{admin: false})
	_, err1 := s.Recent(context.Background(), 10)
	_, err2 := s.Page(context.Background(), 0, false, 10)
	for i, err := range []error{err1, err2} {
		if !errors.Is(err, i18n.ErrForbidden) {
			t.Errorf("чтение %d: не-админу отказ, а не %v", i, err)
		}
	}
	if r.calls != 0 {
		t.Errorf("до репозитория отказ не дошёл бы: %d вызовов", r.calls)
	}
}

func TestAuditServiceReads(t *testing.T) {
	s := NewAuditService(&fakeAuditRepo{}, fakeAccess{admin: true})
	p, err := s.Page(context.Background(), 0, false, 1)
	if err != nil || len(p.Entries) != 1 || !p.More || p.Total != 2 || p.Entries[0].ID != 2 {
		t.Fatalf("страница: %+v %v", p, err)
	}
	if es, err := s.Recent(context.Background(), 5); err != nil || len(es) != 2 {
		t.Errorf("последние: %v %v", es, err)
	}
}

// JSON-форма — контракт API: id наружу не идёт.
func TestAuditEntryDTOJSONShape(t *testing.T) {
	js, _ := json.Marshal(AuditEntryDTO{ID: 7, At: "t", Author: "a", Subject: "s", Text: "x"})
	if string(js) != `{"at":"t","author":"a","subject":"s","text":"x"}` {
		t.Errorf("форма: %s", js)
	}
}
