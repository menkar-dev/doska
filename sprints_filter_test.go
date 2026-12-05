package main

import (
	"strings"
	"testing"
)

// /sprints?project= показывает в спринтах только задачи проекта; без фильтра — сортирует их по проекту.
func TestSprintsPageProjectFilter(t *testing.T) {
	_, srv := checklistBoard(t)
	call(t, srv, "POST", "/api/sprints", map[string]any{"name": "S"}, 201)
	for _, c := range []struct{ project, title string }{{"beta", "Beta one"}, {"alpha", "Alpha one"}, {"beta", "Beta two"}} {
		call(t, srv, "POST", "/api/tasks", map[string]any{"title": c.title, "project": c.project, "sprint": "S", "estimate": 2}, 201)
	}
	page := func(q string) string { return string(call(t, srv, "GET", "/sprints"+q, nil, 200)) }
	f := page("?project=alpha")
	if !strings.Contains(f, "Alpha one") || strings.Contains(f, "Beta one") || strings.Contains(f, "Beta two") {
		t.Fatal("фильтр проекта не применился к спринту")
	}
	all := page("")
	a, b1, b2 := strings.Index(all, "Alpha one"), strings.Index(all, "Beta one"), strings.Index(all, "Beta two")
	if a < 0 || b1 < 0 || b2 < 0 || !(a < b1 && b1 < b2) {
		t.Fatalf("без фильтра задачи не по проекту: alpha=%d beta1=%d beta2=%d", a, b1, b2)
	}
}
