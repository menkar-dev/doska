package jql

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Подпись категории принимается на любом языке каталога, а не только на текущем.
func TestJQLCategoryAcceptsLabelInAnyLanguage(t *testing.T) {
	s := store.NewTestStore(t)
	for _, l := range i18n.Langs {
		q := `category = "` + i18n.Tr(l, "cat.active") + `"`
		if _, err := CompileJQL(context.Background(), s.DB, s.Dialect, q, s.Now()); err != nil {
			t.Fatalf("%s: %q не разобран: %v", l, q, err)
		}
	}
}
