package app

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// заголовок столбца переписывает ORDER BY по позициям лексера.
func TestJQLOrderSplit(t *testing.T) {
	cases := []struct {
		in, head, field string
		desc, ok        bool
	}{
		{"project = doska ORDER BY priority", "project = doska", "priority", false, true},
		{"project = doska order by Updated desc", "project = doska", "updated", true, true},
		{"status != done ORDER BY priority, updated DESC", "status != done", "priority", false, true},
		{"ORDER BY summary", "", "title", false, true},
		{"project = doska", "project = doska", "", false, false},
		// «order by» в кавычках — не сортировка
		{`text ~ "order by priority"`, `text ~ "order by priority"`, "", false, false},
		// запрос не разобрался (кавычка не закрыта) — ничего не трогаем
		{`text ~ "order by`, `text ~ "order by`, "", false, false},
		// юникод до ORDER BY: позиция считается в символах
		{"text ~ \"миграция\" ORDER BY key DESC", "text ~ \"миграция\"", "key", true, true},
		{"id = 3 ORDER BY id", "id = 3", "key", false, true}, // id — псевдоним key
	}
	for _, c := range cases {
		head, field, desc, ok := jqlOrderSplit(c.in)
		if head != c.head || field != c.field || desc != c.desc || ok != c.ok {
			t.Errorf("%q: получили (%q, %q, %v, %v), ждали (%q, %q, %v, %v)", c.in, head, field, desc, ok, c.head, c.field, c.desc, c.ok)
		}
	}
}

func headByKey(hs []listHead, key string) listHead {
	for _, h := range hs {
		if h.Key == key {
			return h
		}
	}
	return listHead{}
}

func sortQuery(t *testing.T, h listHead) string {
	t.Helper()
	u, err := url.Parse(h.URL)
	if err != nil || u.Path != "/search" {
		t.Fatalf("ссылка сортировки %q", h.URL)
	}
	return u.Query().Get("jql")
}

func TestListHeads(t *testing.T) {
	hs := listHeads("project = doska ORDER BY priority", false)
	pr := headByKey(hs, "priority")
	if !pr.Sorted || pr.Desc {
		t.Errorf("priority: %+v, ждали сортировку по возрастанию", pr)
	}
	// Повторный щелчок по сортированному — в обратную сторону.
	if q := sortQuery(t, pr); q != "project = doska ORDER BY priority DESC" {
		t.Errorf("priority ещё раз: %q", q)
	}
	// Несортированный столбец — по возрастанию, ORDER BY заменён, условие цело.
	if q := sortQuery(t, headByKey(hs, "assignee")); q != "project = doska ORDER BY assignee" {
		t.Errorf("assignee: %q", q)
	}
	// Даты — сначала свежие.
	if q := sortQuery(t, headByKey(hs, "updated")); q != "project = doska ORDER BY updated DESC" {
		t.Errorf("updated: %q", q)
	}
	// Из убывающей — в возрастающую.
	hs = listHeads("a = b ORDER BY updated DESC", true)
	up := headByKey(hs, "updated")
	if !up.Sorted || !up.Desc || !strings.HasSuffix(sortQuery(t, up), "ORDER BY updated") {
		t.Errorf("updated desc: %+v %q", up, up.URL)
	}
	if !strings.Contains(up.URL, "archived_projects=1") {
		t.Errorf("архивные проекты потеряны: %q", up.URL)
	}
	// Запрос без ORDER BY: ни один столбец не отмечен.
	for _, h := range listHeads("project = doska", false) {
		if h.Sorted {
			t.Errorf("%s отмечен без ORDER BY", h.Key)
		}
	}
	// Неразобранный запрос — заголовки без ссылок.
	for _, h := range listHeads(`text ~ "oops`, false) {
		if h.URL != "" {
			t.Errorf("%s: ссылка у неразобранного запроса: %q", h.Key, h.URL)
		}
	}
	// Каждая ссылка — запрос, который компилируется и выполняется.
	st := store.NewTestStore(t)
	for _, h := range listHeads("project = infra AND status != done ORDER BY rank", false) {
		if h.URL == "" {
			continue
		}
		if _, err := st.Search(context.Background(), store.SearchInput{JQL: sortQuery(t, h)}); err != nil {
			t.Errorf("%s: %v", h.Key, err)
		}
	}
}

func TestAgo(t *testing.T) {
	if got := ago("не время"); got != "не время" {
		t.Errorf("мусор: %q", got)
	}
}
