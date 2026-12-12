package i18n

import "testing"

func TestPluralForm(t *testing.T) {
	ru := map[int]string{0: "many", 1: "one", 2: "few", 4: "few", 5: "many", 11: "many", 12: "many", 14: "many",
		13: "many", 21: "one", 22: "few", 24: "few", 25: "many", 101: "one", 111: "many", 112: "many", 121: "one", -1: "one", -2: "few", -11: "many"}
	for n, want := range ru {
		if got := pluralForm(LangRU, n); got != want {
			t.Errorf("ru %d: %s, нужно %s", n, got, want)
		}
	}
	for _, n := range []int{0, 1, 2, 5, 11, 21, 101} {
		want := "other"
		if n == 1 {
			want = "one"
		}
		if got := pluralForm(LangEN, n); got != want {
			t.Errorf("en %d: %s, нужно %s", n, got, want)
		}
	}
}

func TestTrnPicksForm(t *testing.T) {
	cases := []struct {
		lang string
		n    int
		want string
	}{
		{LangRU, 1, "1 задача · 3 SP"}, {LangRU, 2, "2 задачи · 3 SP"}, {LangRU, 5, "5 задач · 3 SP"},
		{LangRU, 11, "11 задач · 3 SP"}, {LangRU, 21, "21 задача · 3 SP"},
		{LangEN, 1, "1 issue · 3 SP"}, {LangEN, 2, "2 issues · 3 SP"}, {LangEN, 0, "0 issues · 3 SP"},
	}
	for _, c := range cases {
		if got := TrnWith(c.lang, "bl.count", nil, c.n, 3); got != c.want {
			t.Errorf("%s %d: %q, нужно %q", c.lang, c.n, got, c.want)
		}
	}
	one := 1
	if got := TrnWith(LangRU, "bl.open", nil, &one); got != "1 открытая" {
		t.Errorf("*int: %q", got)
	}
}

func TestTrnFallsBackToDefaultLangForm(t *testing.T) {
	// В ru нет формы other, у en она есть: берётся форма английского по английскому правилу.
	Catalogs[LangEN]["zz.t.one"], Catalogs[LangEN]["zz.t.other"] = "%d x", "%d xs"
	Catalogs[LangRU]["zz.t.one"] = "%d икс"
	defer func() {
		delete(Catalogs[LangEN], "zz.t.one")
		delete(Catalogs[LangEN], "zz.t.other")
		delete(Catalogs[LangRU], "zz.t.one")
	}()
	if got := TrnWith(LangRU, "zz.t", nil, 5); got != "5 xs" {
		t.Errorf("откат: %q", got)
	}
	if got := TrnWith(LangRU, "zz.t", nil, 1); got != "1 икс" {
		t.Errorf("своя форма: %q", got)
	}
}
