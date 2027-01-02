package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// API contract: description and the merge counter are omitted while empty.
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
	u := &fakeUnits{}
	s := NewLabelService(nil, u, fakeAccess{})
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
