package main

import (
	"net/url"
	"strings"
)

// filterJQL — запрос JQL, равный фильтру страницы (доска, бэклог): параметры адреса целиком,
// чтобы «Save filter…» сохраняло то, что видит человек, а не одно поле.
func filterJQL(q url.Values) string {
	var parts []string
	quote := func(v string) string { return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"` }
	add := func(field, v string) {
		if v = strings.TrimSpace(v); v != "" {
			parts = append(parts, field+" = "+quote(v))
		}
	}
	add("project", q.Get("project"))
	add("fixVersion", q.Get("fix_version"))
	add("label", q.Get("tag"))
	var types []string
	for _, c := range q["type"] {
		for _, p := range strings.Split(c, ",") {
			if p = strings.TrimSpace(p); p != "" {
				types = append(types, quote(p))
			}
		}
	}
	if len(types) > 0 {
		parts = append(parts, "type in ("+strings.Join(types, ", ")+")")
	}
	switch s := q.Get("sprint"); s {
	case "", "none":
		if s == "none" {
			parts = append(parts, "sprint is empty")
		}
	case "active":
		parts = append(parts, "sprint in openSprints()")
	default:
		add("sprint", s)
	}
	switch a := q.Get("assignee"); a {
	case "":
	case "mine":
		parts = append(parts, "assignee = currentUser()")
	case "none":
		parts = append(parts, "assignee is empty")
	case "agents":
	default:
		add("assignee", a)
	}
	if truthy(q.Get("blocked")) {
		parts = append(parts, "is:blocked")
	}
	if truthy(q.Get("unestimated")) {
		parts = append(parts, "estimate is empty")
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		parts = append(parts, "text ~ "+quote(v))
	}
	if v := strings.TrimSpace(q.Get("jql")); v != "" {
		parts = append(parts, "("+v+")")
	}
	return strings.Join(parts, " AND ")
}
