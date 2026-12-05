package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// DOSKA-139: sort=score в SQL и scoreOf в Go — одна формула. Порядок списка
// не возрастает по scoreOf (равные после округления — вперемешку), задачи без
// ценности или оценки идут в конце.
func TestScoreOrderMatchesScoreOf(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	cases := []struct{ value, points int }{
		{5, 13}, {3, 8}, // 0.3846 и 0.375 — оба 0.38 после округления
		{1, 3}, {2, 5}, // 0.33 и 0.4
		{5, 1}, {4, 2}, {2, 2}, {1, 13}, {3, 5},
		{0, 0}, // без значений
	}
	for i, c := range cases {
		c := c
		mk(t, s, "t"+string(rune('a'+i)), func(n *NewTask) {
			if c.value > 0 {
				n.Value = &c.value
			}
			if c.points > 0 {
				n.Points = &c.points
			}
		})
	}
	// одна задача только с ценностью, одна только с оценкой — тоже в конец
	mk(t, s, "only-value", func(n *NewTask) { v := 5; n.Value = &v })
	mk(t, s, "only-points", withPoints(1))

	tasks, err := s.List(ctx, Filter{Sort: "score"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != len(cases)+2 {
		t.Fatalf("задач %d", len(tasks))
	}
	seenNil := false
	prev := 1e9
	for _, tk := range tasks {
		if tk.Value == nil || tk.Points == nil {
			seenNil = true
			if tk.Score != nil {
				t.Errorf("%s: score при неполных данных: %v", tk.Title, *tk.Score)
			}
			continue
		}
		if seenNil {
			t.Errorf("%s с score после задач без score", tk.Title)
		}
		want := scoreOf(*tk.Value, *tk.Points)
		if tk.Score == nil || *tk.Score != want {
			t.Errorf("%s: score %v, scoreOf %v", tk.Title, tk.Score, want)
		}
		if want > prev {
			t.Errorf("%s: score %v после %v — порядок sort=score разошёлся со scoreOf", tk.Title, want, prev)
		}
		prev = want
	}
	if !seenNil {
		t.Error("задач без score нет в выдаче")
	}
	if got := scoreOf(1, 3); got != 0.33 {
		t.Errorf("scoreOf(1,3) = %v", got)
	}
	if got := scoreOf(2, 3); got != 0.67 {
		t.Errorf("scoreOf(2,3) = %v", got)
	}
}

// DOSKA-139: ключ удалённого статуса Blocked записан один раз — константой
// legacyBlockedKey; в прочих несистемных .go его нет ни в сравнениях, ни в SQL.
func TestLegacyBlockedKeyDefinedOnce(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	// сравнение со статусом по литералу: EqualFold(..., "blocked") и status = 'blocked'
	re := regexp.MustCompile(`EqualFold\([^)]*"blocked"\)|status\s*=\s*'blocked'`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "schema.go" || f == "seed.go" {
			continue // миграция №25 и сид — историческая запись
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if f == "jql.go" && strings.Contains(line, `val, "blocked"`) {
				continue // флаг is: blocked, не ключ статуса
			}
			if re.MatchString(line) {
				t.Errorf("%s:%d: литерал ключа blocked вместо legacyBlockedKey: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if legacyBlockedKey != "blocked" {
		t.Errorf("legacyBlockedKey = %q", legacyBlockedKey)
	}
}
