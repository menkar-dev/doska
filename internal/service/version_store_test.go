package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Версии на настоящей базе: сервис, репозиторий и сценарии вместе.
func TestVersionServiceWithStore(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	ctx := t.Context()
	svc := New(st).Versions()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "inf", Author: "test"})))
	mk := func(name, rel string) *VersionDTO {
		v, err := svc.Create(ctx, "inf", VersionInputDTO{Name: &name, ReleaseDate: &rel, Author: "test"})
		store.Must(t, err)
		return v
	}
	a, b, c := mk("1.0", "2000-01-01"), mk("1.1", "2999-01-01"), mk("1.2", "2999-06-01")

	if !a.Overdue || b.Overdue {
		t.Errorf("просрочка: 1.0=%v 1.1=%v", a.Overdue, b.Overdue)
	}
	js, _ := json.Marshal(a)
	if strings.Contains(string(js), "Percent") || !strings.Contains(string(js), `"overdue":true`) {
		t.Errorf("JSON-форма: %s", js)
	}

	// Хвост 1.1 уходит сначала в ближайшую следующую, потом в остальные; в себя — нет.
	ts, err := svc.ReleaseTargets(ctx, b.ID)
	store.Must(t, err)
	if len(ts) != 2 || ts[0].ID != c.ID || ts[1].ID != a.ID {
		t.Errorf("цели переноса: %+v", ts)
	}

	// Выпущенной цели не нужны.
	if _, err := svc.Release(ctx, c.ID, ReleaseInputDTO{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if ts, err := svc.ReleaseTargets(ctx, c.ID); err != nil || len(ts) != 0 {
		t.Errorf("выпущенная: %v %v", ts, err)
	}
	if vs, err := svc.List(ctx, "inf", false); err != nil || len(vs) != 2 {
		t.Errorf("только невыпущенные: %d %v", len(vs), err)
	}
	if _, err := svc.Get(ctx, 9999); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет версии: %v", err)
	}
	if _, err := svc.List(ctx, "nope", true); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет проекта: %v", err)
	}
	if id, err := svc.ID(ctx, "inf", "1.1"); err != nil || id != b.ID {
		t.Errorf("номер по имени: %d %v", id, err)
	}
}
