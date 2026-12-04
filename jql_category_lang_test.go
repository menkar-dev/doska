package main

import "testing"

// DOSKA-84, ревью: подпись категории принимается на любом языке каталога, а не только на текущем.
func TestJQLCategoryAcceptsLabelInAnyLanguage(t *testing.T) {
	s := newTestStore(t)
	for _, l := range langs {
		q := `category = "` + tr(l, "cat.active") + `"`
		if _, err := compileJQL(s.db, s.d, q, s.now()); err != nil {
			t.Fatalf("%s: %q не разобран: %v", l, q, err)
		}
	}
}
