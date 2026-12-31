//go:build ui

package web

import (
	"fmt"
	"strings"
	"testing"
)

// layoutBreak is a fault made on purpose and the answer the probe owes to it.
type layoutBreak struct {
	name   string
	lanes  string
	folded bool // the columns are collapsed
	moved  bool // the board is scrolled
	css    string
	rule   string
	where  string // a part of the name of the text's element or of the box
}

// The first three are the faults the owner found on screenshots: their old CSS is put back over the fix.
var layoutBreaks = []layoutBreak{
	{name: "DOSKA-404: a collapsed column shows its cards at size M", lanes: "none", folded: true,
		css: `.board.m .col.collapsed > .card { display: flex !important; }`, rule: "shown", where: "article.card"},
	{name: "DOSKA-408: the name of a collapsed column lies on its coloured heading", lanes: "none", folded: true,
		css: `.board .colh.collapsed .vt { top: 26px !important; }`, rule: "edge", where: "h2.colh"},
	{name: "DOSKA-408: on a grouped board the longest name touches the bottom of its heading", lanes: "epic", folded: true,
		css: `.board:not([data-lanes="none"]) .colh.collapsed { padding: 8px 0 0 !important; }`, rule: "tight", where: "button.vt"},

	{name: "a title in one line with no ellipsis", lanes: "none",
		css: `.board .card .title { display: block !important; white-space: nowrap !important; }`, rule: "cut", where: "a.title"},
	{name: "a card without its padding", lanes: "none",
		css: `.board .card { padding: 0 !important; }`, rule: "tight", where: "article.card"},
	{name: "the count of a column drawn over its name", lanes: "none",
		css: `.board .colh:not(.collapsed) .n { margin-left: -60px !important; }`, rule: "overlap", where: "span.n"},
	{name: "the count of a column as a patch on its name", lanes: "none",
		css: `.board .colh:not(.collapsed) .n { position: absolute !important; left: 14px !important; background: var(--panel) !important; }`, rule: "covered", where: "span.n"},
	{name: "a collapsed column shorter than its name", lanes: "none", folded: true,
		css: `.board .col.collapsed { height: 40px !important; min-height: 0 !important; align-self: start !important; }`, rule: "edge", where: "div.col"},
	{name: "a heading the scrolled cards show through", lanes: "none", moved: true,
		css: `.board .colh { background: transparent !important; }`, rule: "overlap", where: "colh"},
	{name: "a page wider than its window", lanes: "none",
		css: `#main { min-width: 2400px !important; }`, rule: "sideways", where: ""},
	{name: "a hidden bar laid out", lanes: "none",
		css: `.yt-selbar[hidden] { display: flex !important; }`, rule: "shown", where: "yt-selbar"},
}

// TestBrowserLayoutGuardCatches breaks the board on purpose, one place at a time, and asks the probe: a guard that
// stopped seeing is worse than none.
func TestBrowserLayoutGuardCatches(t *testing.T) {
	uiTest(t, func(u *U) {
		project, sprint, _ := u.layoutDemo()
		for i := 0; i < 8; i++ {
			u.task(project, longTaskEN, map[string]any{"sprint": id(sprint), "estimate": 3})
		}
		u.login()
		u.slowRefresh()
		// without the open faults: here every answer counts
		g := newLayoutGuard(u, layoutSkips)
		g.setLang("en")
		g.window(1366, false)
		cols := []string{"ready", "in_progress", "review", "waiting_owner", "done"}
		for _, lanes := range []string{"none", "epic"} {
			u.open("/?project=" + project + "&sprint=active&size=m&lanes=" + lanes)
			u.wait("the board", `document.querySelectorAll(".board .card").length > 5`)
			for _, b := range layoutBreaks {
				if b.lanes != lanes {
					continue
				}
				u.js(layoutFoldJS(b.folded, cols...), nil)
				if b.moved && u.jsInt(fmt.Sprintf(layoutMoveJS, 137)) == 0 {
					u.Errorf("%s: nothing scrolls on the board", b.name)
				}
				was := map[string]bool{}
				before, _ := g.probe("", "", b.moved)
				for _, f := range before {
					was[f.String()] = true
				}
				u.js(`(() => { const s = document.createElement("style"); s.id = "layout-break"; s.textContent = `+jsq(b.css)+`; document.head.append(s); })()`, nil)
				var said []string
				caught := false
				after, _ := g.probe("", "", b.moved)
				for _, f := range after {
					if was[f.String()] {
						continue
					}
					said = append(said, f.String())
					caught = caught || f.Rule == b.rule && strings.Contains(f.El+" "+f.Box, b.where)
				}
				u.js(`document.getElementById("layout-break").remove()`, nil)
				if b.moved {
					u.js(fmt.Sprintf(layoutMoveJS, 0), nil)
				}
				if !caught {
					if len(said) > 12 {
						said = append(said[:12], fmt.Sprintf("and %d more", len(said)-12))
					}
					u.Errorf("%s: the probe did not answer with %q at %q; it said:\n  %s", b.name, b.rule, b.where, strings.Join(said, "\n  "))
				}
			}
		}
		u.open("/sprints/999999")
		_, texts := g.probe("", "", false)
		if why := g.unfit(texts); why != "an error page" {
			u.Errorf("an error page passes as a screen: %q", why)
		}
		u.open("/dashboard")
		u.js(`document.body.textContent = ""`, nil)
		_, texts = g.probe("", "", false)
		if why := g.unfit(texts); why != "no text to look at" {
			u.Errorf("an empty screen passes: %q", why)
		}
	})
}
