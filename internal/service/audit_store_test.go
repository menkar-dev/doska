package service

import (
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Журнал на настоящей базе: записи единиц работы читаются сервисом, страницы идут по id.
func TestAuditServiceWithStore(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	ctx := t.Context()
	svc := New(st)
	for _, k := range []string{"aa", "bb", "cc"} {
		_, err := svc.Labels().Create(ctx, LabelInputDTO{Key: k, Author: "test"})
		store.Must(t, err)
	}
	p, err := svc.Audit().Page(ctx, 0, false, 2)
	store.Must(t, err)
	if len(p.Entries) != 2 || !p.More || p.Total < 3 || p.Entries[0].ID <= p.Entries[1].ID {
		t.Fatalf("страница по убыванию: %+v", p)
	}
	next, err := svc.Audit().Page(ctx, p.Entries[1].ID, false, 100)
	store.Must(t, err)
	if next.More || len(next.Entries) != p.Total-2 {
		t.Errorf("хвост: %d из %d", len(next.Entries), p.Total)
	}
}
