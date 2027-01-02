package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type fakeAuditRepo struct {
	issue.AuditRepo
	calls int
}

func (r *fakeAuditRepo) AuditCount(context.Context) (int, error) { r.calls++; return 0, nil }

func (r *fakeAuditRepo) AuditEntries(context.Context, int64, bool, int) ([]issue.AuditEntry, error) {
	r.calls++
	return nil, nil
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

func TestAuditEntryDTOJSONShape(t *testing.T) {
	js, _ := json.Marshal(AuditEntryDTO{ID: 7, At: "t", Author: "a", Subject: "s", Text: "x"})
	if string(js) != `{"at":"t","author":"a","subject":"s","text":"x"}` {
		t.Errorf("форма: %s", js)
	}
}
