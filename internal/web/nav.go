package web

import "net/url"

type navItem struct{ Key, Href, Label, Hint string }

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

func (c common) nav(keep func(main, here bool) bool) []navItem {
	var out []navItem
	for _, p := range navPages {
		if !keep(p.main, p.key == c.Nav) {
			continue
		}
		it := navItem{Key: p.key, Href: p.path, Label: c.Tr("nav." + p.key)}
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

// the open page stays in the row even when it belongs to "More"
func (c common) NavRow() []navItem {
	return c.nav(func(main, here bool) bool { return main || here })
}

func (c common) NavMore() []navItem {
	return c.nav(func(main, here bool) bool { return !main && !here })
}
