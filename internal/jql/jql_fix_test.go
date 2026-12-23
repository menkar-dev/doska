package jql

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// want — запрос, который обязан быть среди вариантов; пусто — вариантов быть не должно.
var fixCases = []struct{ name, q, want string }{
	{"поле", `statsu = done`, `status = done`},
	{"поле с пробелами", `  priorty = P1`, `priority = P1`},
	{"оператор словом", `type IM (bug, task)`, `type IN (bug, task)`},
	{"союз", `type = bug adn priority = P1`, `type = bug AND priority = P1`},
	{"пропущен AND", `type = bug status = done`, `type = bug AND status = done`},
	{"пропущен BY", `type = bug ORDER priority`, `type = bug ORDER BY priority`},
	{"функция", `assignee = curentUser()`, `assignee = currentUser()`},
	{"функция спринта", `sprint in opnSprints()`, `sprint in openSprints()`},
	{"статус", `status = dnoe`, `status = done`},
	{"проект", `project = infr`, `project = infra`},
	{"тип", `type = bgu`, `type = bug`},
	{"сортировка", `type = bug ORDER BY priorty`, `type = bug ORDER BY priority`},
	{"кавычка", `text ~ "вход`, `text ~ "вход"`},
	{"кавычка в середине", `status = "done AND type = bug`, `status = "done" AND type = bug`},
	{"скобка", `(type = bug OR type = task`, `(type = bug OR type = task)`},
	{"скобка списка", `type in (bug, task`, `type in (bug, task)`},
	{"скобка до ORDER", `(type = bug ORDER BY priority`, `(type = bug) ORDER BY priority`},
	{"лишнее слово", `type = bug junk`, `type = bug`},
	{"хвостовой AND", `type = bug AND`, `type = bug`},
	{"значение из слов", `text ~ падает вход`, `text ~ "падает вход"`},
	{"==", `type == bug`, `type = bug`},
	{"&&", `type = bug && priority = P1`, `type = bug AND priority = P1`},
	{"||", `type=bug||type=task`, `type=bug OR type=task`},
	{"непонятное", `zzzzzz`, ``},
	{"незнакомый статус", `status = qwertyuiop`, ``},
	{"только поле", `status =`, ``},
}

func TestJqlFixes(t *testing.T) {
	s, _ := jqlStore(t)
	g, ctx := suggester(s), context.Background()
	for _, c := range fixCases {
		se, err := g.Explain(ctx, c.q)
		if err != nil || se == nil {
			t.Errorf("%s %q: %v %v", c.name, c.q, se, err)
			continue
		}
		var got []string
		for _, f := range se.Fixes {
			got = append(got, f.Query)
		}
		if c.want == "" && len(got) > 0 || c.want != "" && !slices.Contains(got, c.want) {
			t.Errorf("%s %q: варианты %q, ждали %q", c.name, c.q, got, c.want)
		}
	}
}

// Любой предложенный вариант разбирается — и на изуродованных запросах тоже.
func TestJqlFixesAlwaysParse(t *testing.T) {
	s, _ := jqlStore(t)
	g, ctx := suggester(s), context.Background()
	base := []string{
		`project = infra AND status != done ORDER BY priority DESC, updated`,
		`(type in (bug, task) OR label = ui) AND assignee = currentUser()`,
		`text ~ "вход" AND sprint in openSprints() AND NOT priority = P1`,
	}
	var queries []string
	for _, c := range fixCases {
		queries = append(queries, c.q)
	}
	for _, q := range base {
		rs := []rune(q)
		for i := range rs {
			queries = append(queries, string(rs[:i])+string(rs[i+1:]), string(rs[:i]), string(rs[:i])+`"`+string(rs[i:]), string(rs[:i])+` x `+string(rs[i:]))
		}
	}
	offered := 0
	for _, q := range queries {
		se, err := g.Explain(ctx, q)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		if se == nil {
			continue
		}
		if len(se.Fixes) > fixMax {
			t.Errorf("%q: вариантов %d", q, len(se.Fixes))
		}
		for _, f := range se.Fixes {
			offered++
			if err := s.SuggestRepo().ValidateJQL(ctx, f.Query); err != nil {
				t.Errorf("%q: вариант %q не разбирается: %v", q, f.Query, err)
			}
			if f.Text == "" || strings.TrimSpace(f.Query) == "" {
				t.Errorf("%q: пустой вариант %+v", q, f)
			}
		}
	}
	if offered < 50 {
		t.Errorf("вариантов на %d запросов: %d — проверка пустая", len(queries), offered)
	}
}
