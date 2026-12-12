package store

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func TestWatchRefusesServiceNames(t *testing.T) {
	s := NewTestStore(t)
	id := Mk(t, s, "x")
	for _, who := range []string{"api", "неизвестно"} {
		if _, err := s.Watch(context.Background(), id, who, true); !errors.Is(err, i18n.ErrInvalid) {
			t.Fatalf("%s следит: %v", who, err)
		}
	}
}
