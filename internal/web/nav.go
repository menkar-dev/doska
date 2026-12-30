package web

import (
	"net/url"
	"slices"
)

type navItem struct {
	Key, Href, Label, Hint string
	Second                 bool // moves to "More" when the window is narrow
}

var navPages = []struct {
	key, path, hint string
	main, scoped    bool
}{
	{key: "dashboard", path: "/dashboard", main: true},
	{key: "board", path: "/", main: true},
	{key: "status", path: "/status", hint: "nav.status.hint", scoped: true},
	{key: "backlog", path: "/backlog", main: true},
	{key: "sprints", path: "/sprints", main: true, scoped: true},
	{key: "releases", path: "/releases", scoped: true},
	{key: "search", path: "/search"},
	{key: "reports", path: "/reports", main: true, scoped: true},
	{key: "roadmap", path: "/roadmap", scoped: true},
	{key: "activity", path: "/activity", scoped: true},
}

// NavRow is every page: a wide window shows them all.
func (c common) NavRow() []navItem {
	var out []navItem
	for _, p := range navPages {
		it := navItem{Key: p.key, Href: p.path, Label: c.Tr("nav." + p.key), Second: !p.main && p.key != c.Nav}
		if v := c.Query.Get("project"); p.scoped && v != "" {
			it.Href += "?project=" + url.QueryEscape(v)
		}
		if p.hint != "" {
			it.Hint = c.Tr(p.hint)
		}
		out = append(out, it)
	}
	return out
}

func (c common) NavMore() []navItem {
	return slices.DeleteFunc(c.NavRow(), func(it navItem) bool { return !it.Second })
}
