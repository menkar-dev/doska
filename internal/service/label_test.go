package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Сервис меток на фейках портов: ни базы, ни store.

type fakeLabelRepo struct {
	issue.LabelRepo
	list []*issue.Label
}

func (r *fakeLabelRepo) Labels(context.Context) ([]*issue.Label, error) { return r.list, nil }

func (r *fakeLabelRepo) Label(_ context.Context, key string) (*issue.Label, bool, error) {
	for _, l := range r.list {
		if l.Key == key {
			c := *l
			return &c, true, nil
		}
	}
	return nil, false, nil
}

func newLabelSvc(admin bool) (*LabelService, *fakeUnits) {
	r := &fakeLabelRepo{list: []*issue.Label{{Key: "ui", Name: "Интерфейс", Color: "#ff0000", Usage: 3}, {Key: "api", Name: "api"}}}
	u := &fakeUnits{}
	return NewLabelService(r, u, fakeAccess{admin: admin}), u
}

func TestLabelServiceReads(t *testing.T) {
	ctx := context.Background()
	s, _ := newLabelSvc(false)
	ls, err := s.List(ctx)
	if err != nil || len(ls) != 2 || ls[0].Usage != 3 {
		t.Fatalf("список: %+v %v", ls, err)
	}
	if l, err := s.Get(ctx, "ui"); err != nil || l.Name != "Интерфейс" {
		t.Errorf("Get: %+v %v", l, err)
	}
	if _, err := s.Get(ctx, "нет"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет метки: %v", err)
	}
}

// JSON-форма — контракт API: описание и счётчик слияния опускаются, пока пусты.
func TestLabelDTOJSONShape(t *testing.T) {
	js, _ := json.Marshal(&LabelDTO{Key: "a", Name: "A", Color: ""})
	if string(js) != `{"key":"a","name":"A","color":"","usage":0}` {
		t.Errorf("форма: %s", js)
	}
	js, _ = json.Marshal(&LabelDTO{Key: "a", Description: "d", Skipped: 2})
	if !strings.Contains(string(js), `"description":"d"`) || !strings.Contains(string(js), `"skipped_archived":2`) {
		t.Errorf("форма: %s", js)
	}
}

func TestLabelServiceWritesRequireAdmin(t *testing.T) {
	ctx := context.Background()
	s, u := newLabelSvc(false)
	_, err1 := s.Create(ctx, LabelInputDTO{Key: "x"})
	_, err2 := s.Update(ctx, "ui", LabelInputDTO{})
	_, err3 := s.Merge(ctx, "api", "ui", "t")
	_, err4 := s.Delete(ctx, "ui", 0, "t")
	for i, err := range []error{err1, err2, err3, err4} {
		if !errors.Is(err, i18n.ErrForbidden) {
			t.Errorf("запись %d: не-админу отказ, а не %v", i, err)
		}
	}
	if u.writes != 0 {
		t.Errorf("до единицы работы отказ не дошёл бы: %d записей", u.writes)
	}
}

func TestLabelServiceWritesReachUnitOfWork(t *testing.T) {
	ctx := context.Background()
	s, u := newLabelSvc(true)
	if _, err := s.Create(ctx, LabelInputDTO{Key: "x"}); !errors.Is(err, errWrote) {
		t.Errorf("создание идёт в транзакцию: %v", err)
	}
	if _, err := s.Update(ctx, "ui", LabelInputDTO{}); !errors.Is(err, errWrote) {
		t.Errorf("правка идёт в транзакцию: %v", err)
	}
	if _, err := s.Merge(ctx, "api", "ui", "t"); !errors.Is(err, errWrote) {
		t.Errorf("слияние идёт в транзакцию: %v", err)
	}
	if _, err := s.Delete(ctx, "ui", 0, "t"); !errors.Is(err, errWrote) {
		t.Errorf("удаление идёт в транзакцию: %v", err)
	}
	// Отказ валидации приходит до транзакции.
	if _, err := s.Create(ctx, LabelInputDTO{Key: "a,b"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("ключ: %v", err)
	}
	if _, err := s.Merge(ctx, "ui", "ui", "t"); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("слияние в себя: %v", err)
	}
	if u.writes != 4 {
		t.Errorf("записей: %d", u.writes)
	}
}
