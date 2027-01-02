//go:build ui

package web

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The probe: what it measures and how is told at its top.
//
//go:embed testdata/layout_probe.js
var layoutProbeJS string

type layoutFault struct {
	Rule  string  `json:"rule"`
	El    string  `json:"el"`
	Text  string  `json:"text"`
	Px    float64 `json:"px"`
	Box   string  `json:"box"`
	Side  string  `json:"side"`
	Other string  `json:"other"`
	// of the text, in the window
	At []float64 `json:"at"`
}

func (f layoutFault) String() string {
	at := map[string]string{"l": "left", "t": "top", "r": "right", "b": "bottom"}[f.Side]
	switch f.Rule {
	case "overlap":
		return fmt.Sprintf("overlap   %q in %s lies over %q in %s by %g px", f.Text, f.El, f.Other, f.Box, f.Px)
	case "edge":
		if f.Side == "across" {
			return fmt.Sprintf("edge      %q in %s lies across the edge of %s, about %g px of it", f.Text, f.El, f.Box, f.Px)
		}
		return fmt.Sprintf("edge      %q in %s sticks %g px out of the %s of %s", f.Text, f.El, f.Px, at, f.Box)
	case "cut":
		switch f.Side {
		case "line":
			return fmt.Sprintf("cut       %q in %s loses a whole line in %s, no ellipsis", f.Text, f.El, f.Box)
		case "placeholder":
			return fmt.Sprintf("cut       the placeholder %q of %s does not fit by %g px, no ellipsis", f.Text, f.El, f.Px)
		}
		return fmt.Sprintf("cut       %q in %s is cut by %g px at the %s of %s, no ellipsis", f.Text, f.El, f.Px, at, f.Box)
	case "tight":
		return fmt.Sprintf("tight     %q in %s is %g px from the %s of %s", f.Text, f.El, f.Px, at, f.Box)
	case "covered":
		return fmt.Sprintf("covered   %q in %s is partly under %s, about %g px of it", f.Text, f.El, f.Box, f.Px)
	case "sideways":
		return fmt.Sprintf("sideways  %s is %g px wider than the window: %s", f.El, f.Px, f.Text)
	case "shown":
		return fmt.Sprintf("shown     %s is laid out in %s", f.Text, f.Box)
	}
	return fmt.Sprintf("%-9s %q in %s %s %g", f.Rule, f.Text, f.El, f.Box, f.Px)
}

// A place the guard does not report: Sel is the element of the text, Other the box or text when exact.
// An entry that matches nothing fails the guard, so the lists stay short and true.
type layoutSkip struct {
	Rule  string `json:"rule"`
	Sel   string `json:"sel"`
	Other string `json:"other,omitempty"`
	Why   string `json:"-"`
}

// Places where a rule is broken on purpose.
var layoutSkips = []layoutSkip{
	{Rule: "tight", Sel: ".yt-ava", Why: "two initials fill a round avatar from side to side: that is its design, and a wide font leaves 2 px"},
	{Rule: "tight", Sel: ".jql-hl span", Why: "the tint of a value in a query lies under the letters of the field, a padding would move them off"},
}

// Faults the guard found and left open, each with its own card. Other keeps an entry narrow.
// It names the box or the other text.
var layoutOpen = []layoutSkip{
	{Rule: "overlap", Sel: "svg.cfd text[text-anchor=middle]", Other: "svg.cfd text[text-anchor=middle]", Why: "DOSKA-420: the dates under a narrow chart run into each other, they are drawn on the server"},
	{Rule: "cut", Sel: ".grp-h .grp-meta", Other: ".grp", Why: "DOSKA-421: on a phone the heading of a group does not fit, its count and progress are cut by the box of the group"},
}

// Nothing matching None inside When may be laid out, nor When itself.
type layoutHidden struct {
	When string `json:"when"`
	None string `json:"none,omitempty"`
}

var layoutHiddens = []layoutHidden{
	{When: `[hidden]:not([hidden="until-found"])`},
	{When: "dialog:not([open])"},
	{When: ".board .col.collapsed", None: ".card"},
	{When: ".board .col.lane-off"},
	{When: ".yt-backlog.collapsed", None: ":scope > :not(.colh)"},
	{When: ".grp.collapsed", None: ":scope > .grp-body, :scope > tr:not(.grp-row)"},
}

// The windows, width to height.
var layoutWindows = map[int]int{1920: 1080, 1366: 768, 390: 844}

// Every two values of English and Russian meet in one of the six looks; Kazakh is checked where room is short.
var layoutLooks = []struct {
	lang  string
	width int
	dark  bool
}{
	{"en", 1920, false}, {"en", 1366, true}, {"en", 390, false},
	{"ru", 1920, true}, {"ru", 1366, false}, {"ru", 390, true},
	{"kk", 1366, false}, {"kk", 390, false},
}

// A screen in one state, opened once per language and probed in that language's looks.
type layoutPage struct {
	name  string
	path  string
	ready string // the page is there
	do    string // JS that brings the state, harmless when already there
	then  string // the state is there
	root  string // the probe looks only inside it, as in a dialog
	over  string // lies over the page by design, such as an open menu
	moved bool   // one more probe with every scrolling area moved
}

func layoutPages(w *layoutWorld) []layoutPage {
	demo, heading := "?project="+w.Demo, `!!document.querySelector("#main > *")`
	rows, cards := `!!document.querySelector(".backlog .row")`, `document.querySelectorAll(".board .card").length > 5`
	long := []string{"ready", "doing", "review", "owner", "done"}
	return []layoutPage{
		{name: "board long names, open", path: "/?project=" + w.Long + "&sprint=&lanes=epic", ready: cards, do: layoutFoldJS(false, long...)},
		{name: "board long names, collapsed", path: "/?project=" + w.Long + "&sprint=&lanes=epic", ready: cards, do: layoutFoldJS(true, long...)},
		{name: "board long names, collapsed, no groups", path: "/?project=" + w.Long + "&sprint=&lanes=none", ready: cards, do: layoutFoldJS(true, long...)},
		{name: "board long names, an empty column opened", path: "/?project=" + w.Long + "&sprint=&lanes=none", ready: cards,
			do: layoutFoldJS(false, long...) + ";" + layoutEmptyJS, then: `!!document.querySelector(".board .colh[data-empty]:not(.collapsed)")`},
		{name: "board long names, an empty column opened, by epic", path: "/?project=" + w.Long + "&sprint=&lanes=epic", ready: cards,
			do: layoutFoldJS(false, long...) + ";" + layoutEmptyJS, then: `!!document.querySelector(".board .colh[data-empty]:not(.collapsed)")`},
		{name: "board of a new project", path: "/?project=" + w.Blank, ready: `!!document.querySelector(".board .colh")`},
		{name: "board of a new project, by epic", path: "/?project=" + w.Blank + "&lanes=epic", ready: `!!document.querySelector(".board .colh")`},
		{name: "board filters", path: "/" + demo + "&sprint=active", ready: cards, do: `document.querySelector("details.yt-filters").open = true`, over: ".menu-box"},
		{name: "top menu", path: "/dashboard", ready: `!!document.querySelector("details.me")`, do: `document.querySelector("details.me").open = true`, over: ".menu-box"},
		{name: "simple board", path: "/?project=" + w.Simple, ready: `!!document.querySelector(".scard")`, moved: true},
		{name: "simple card", path: "/?project=" + w.Simple, ready: `!!document.querySelector(".scard")`,
			do:   fmt.Sprintf(`document.querySelector("[data-cardwin]") || document.querySelector('.scard[data-id="%d"] .stitle').click()`, w.Card),
			then: `!!document.querySelector("[data-cardwin]")`},
		{name: "backlog", path: "/backlog" + demo, ready: rows, moved: true},
		{name: "backlog by epic", path: "/backlog" + demo + "&group=epic", ready: rows},
		{name: "backlog by assignee", path: "/backlog" + demo + "&group=assignee", ready: rows},
		{name: "backlog filters", path: "/backlog" + demo, ready: rows,
			do:   `(() => { const b = document.querySelector("[data-panel-toggle=bl-filters]"); if (b.getAttribute("aria-expanded") !== "true") b.click(); })()`,
			then: `!document.querySelector("#bl-filters").hidden`},
		{name: "planning", path: "/sprints/plan" + demo, ready: `!!document.querySelector("li.sp-row")`, moved: true},
		{name: "planning by epic", path: "/sprints/plan" + demo + "&group=epic", ready: `!!document.querySelector("li.sp-row")`},
		{name: "sprints", path: "/sprints", ready: `!!document.querySelector("article.sprint")`, moved: true},
		{name: "sprints by assignee", path: "/sprints?group=assignee&closed=1", ready: `!!document.querySelector("article.sprint")`},
		{name: "closed sprint", path: "/sprints/" + id(w.Closed), ready: heading},
		{name: "issue", path: "/browse/" + id(w.Issue), ready: `!!document.querySelector(".yt-fields .fr")`, moved: true},
		{name: "issue long", path: "/browse/" + id(w.Rich), ready: `!!document.querySelector(".yt-fields .fr")`, moved: true},
		{name: "new issue", path: "/backlog" + demo, ready: rows,
			do:   `document.querySelector("#dlg-issue").open || document.querySelector('header [data-new="issue"]').click()`,
			then: `document.querySelector("#dlg-issue").open`, root: "#dlg-issue"},
		{name: "new sprint", path: "/sprints", ready: `!!document.querySelector("article.sprint")`,
			do:   `document.querySelector("#dlg-sprint").open || document.querySelector('[data-new="sprint"]').click()`,
			then: `document.querySelector("#dlg-sprint").open`, root: "#dlg-sprint"},
		{name: "search", path: "/search?jql=" + "project+%3D+" + w.Demo, ready: `!!document.querySelector(".search-results")`, moved: true},
		{name: "search by epic", path: "/search?group=epic&jql=" + "project+%3D+" + w.Demo, ready: `!!document.querySelector(".search-results")`},
		{name: "reports", path: "/reports" + demo, ready: `!!document.querySelector(".report")`},
		{name: "dashboard", path: "/dashboard", ready: `!!document.querySelector(".report")`},
		{name: "status", path: "/status", ready: heading},
		{name: "releases", path: "/releases" + demo, ready: heading},
		{name: "roadmap", path: "/roadmap" + demo, ready: heading},
		{name: "inbox", path: "/inbox", ready: heading},
		{name: "activity", path: "/activity", ready: heading},
		{name: "account", path: "/account", ready: heading},
		{name: "settings", path: "/settings", ready: heading},
		{name: "settings of a project", path: "/settings/projects/" + w.Demo, ready: heading},
		{name: "settings of the workspace", path: "/settings/workspace", ready: heading},
		{name: "settings users", path: "/settings/users", ready: heading},
		{name: "settings permissions", path: "/settings/permissions", ready: heading},
	}
}

// Collapses or opens the named board columns; the backlog panel is "panel:backlog".
func layoutFoldJS(on bool, keys ...string) string {
	k, _ := json.Marshal(keys)
	return fmt.Sprintf(`((keys, on) => { for (const h of document.querySelectorAll("#main .colh")) {
  if (!keys.includes(h.dataset.col) || h.hasAttribute("data-empty") || h.classList.contains("collapsed") === on) continue;
  h.querySelector(on ? ".cc" : ".vt").click(); } })(%s, %t)`, k, on)
}

// Opens the strips of the empty columns.
const layoutEmptyJS = `(() => { const all = document.querySelectorAll(".board .colh[data-empty]");
  if (!all.length) throw new Error("no empty column");
  for (const h of all) if (h.classList.contains("collapsed")) h.querySelector(".vt").click(); })()`

// Moves every scrollable area a little down and right, or back. A body that hides its overflow does not
// scroll, whatever sticks out.
const layoutMoveJS = `((by) => { let n = 0; const top = document.scrollingElement;
  const still = /hidden|clip/.test(getComputedStyle(document.body).overflowY + getComputedStyle(document.documentElement).overflowY);
  for (const e of [top, ...document.querySelectorAll("body *")]) {
    const s = getComputedStyle(e);
    if (e === top ? still : !/auto|scroll/.test(s.overflowX + s.overflowY)) continue;
    if (e.scrollHeight - e.clientHeight > 8) { e.scrollTop = by; n++; }
    if (e !== top && e.scrollWidth - e.clientWidth > 8) { e.scrollLeft = by; n++; }
  }
  return n; })(%d)`

type layoutFinding struct {
	layoutFault
	n       int
	states  []string
	picture string
}

type layoutGuard struct {
	u      *U
	skips  []layoutSkip
	lang   string
	width  int
	dark   bool
	found  map[string]*layoutFinding
	keys   []string
	used   map[int]bool
	probes int
	texts  int
}

func newLayoutGuard(u *U, skips []layoutSkip) *layoutGuard {
	return &layoutGuard{u: u, skips: skips, found: map[string]*layoutFinding{}, used: map[int]bool{}}
}

func (g *layoutGuard) window(width int, dark bool) {
	u := g.u
	if width != g.width {
		u.viewport(width, layoutWindows[width])
		// A phone has no pointer to hover with, and its controls are taller.
		u.cdp("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": width < 700, "maxTouchPoints": 1})
		// Not innerWidth: a page wider than a phone is shown zoomed out and innerWidth grows with it.
		u.wait("the window", fmt.Sprintf(`matchMedia("(width: %dpx)").matches`, width))
		g.width = width
	}
	u.dark(dark)
	u.wait("the theme", fmt.Sprintf(`matchMedia("(prefers-color-scheme: dark)").matches === %t`, dark))
	g.dark = dark
}

func (g *layoutGuard) setLang(lang string) {
	if lang != g.lang {
		g.u.lang(lang)
		g.lang = lang
	}
}

// A wait that does not stop the guard: a state that did not come is reported and other screens go on.
func (g *layoutGuard) ready(name, expr string) bool {
	if expr == "" {
		return true
	}
	deadline := time.Now().Add(waitTimeout())
	for {
		var ok bool
		err := g.u.evalErr("!!("+expr+")", &ok)
		if err == nil && ok {
			return true
		}
		if time.Now().After(deadline) {
			g.u.Errorf("%s: the state did not come: %s (%v) at %s", g.state(name), expr, err, g.u.url())
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (g *layoutGuard) do(name, js string) bool {
	if js == "" {
		return true
	}
	var bad string
	if err := g.u.evalErr(`(() => { try { `+js+`; return ""; } catch (e) { return String(e); } })()`, &bad); err != nil || bad != "" {
		g.u.Errorf("%s: %s %v\n%s", g.state(name), bad, err, js)
		return false
	}
	return true
}

func (g *layoutGuard) state(name string) string {
	theme := "light"
	if g.dark {
		theme = "dark"
	}
	return fmt.Sprintf("%s %s %d %s", name, g.lang, g.width, theme)
}

// root narrows the probe to a dialog, over names what lies over the page by design, moved says the areas are
// scrolled and a sticky heading may hide a line.
func (g *layoutGuard) probe(root, over string, moved bool) ([]layoutFault, int) {
	u := g.u
	// Nothing is under the pointer: a hovered card shows its tools over its priority.
	u.cdp("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": g.width - 2, "y": 2})
	overs := []string{}
	if over != "" {
		overs = append(overs, over)
	}
	opts, _ := json.Marshal(map[string]any{"root": root, "scrolled": moved, "over": overs, "hidden": layoutHiddens, "skip": g.skips})
	var res struct {
		Faults []layoutFault `json:"faults"`
		Used   []int         `json:"used"`
		Texts  int           `json:"texts"`
	}
	// After two frames: a ResizeObserver answers after the callbacks of the first.
	u.js("Promise.race([new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))), new Promise((r) => setTimeout(r, 100))]).then(() => ("+layoutProbeJS+")("+string(opts)+"))", &res)
	g.probes++
	g.texts += res.Texts
	for _, i := range res.Used {
		g.used[i] = true
	}
	return res.Faults, res.Texts
}

// Why a probe of this page proves nothing: an error page has its places right too.
func (g *layoutGuard) unfit(texts int) string {
	if g.u.jsBool(`!!document.querySelector(".errpage")`) {
		return "an error page"
	}
	if texts == 0 {
		return "no text to look at"
	}
	return ""
}

var layoutVolatile = regexp.MustCompile(`\[[^\]]*\]|\.(p[0-9]|is-blocked|unest|on|over|filtered)\b`)

// Keeps one finding per fault met in many states.
func (g *layoutGuard) check(name, root, over string, moved bool) {
	state := g.state(name)
	faults, texts := g.probe(root, over, moved)
	if why := g.unfit(texts); why != "" {
		g.u.Errorf("%s: %s at %s", state, why, g.u.url())
		return
	}
	for _, f := range faults {
		key := f.Rule + " " + layoutVolatile.ReplaceAllString(f.El, "") + " " + layoutVolatile.ReplaceAllString(f.Box, "") + " " + f.Side
		fd := g.found[key]
		if fd == nil {
			fd = &layoutFinding{layoutFault: f}
			g.found[key] = fd
			g.keys = append(g.keys, key)
			fd.picture = g.picture(f, len(g.keys))
		}
		fd.n++
		if len(fd.states) == 0 || fd.states[len(fd.states)-1] != state {
			fd.states = append(fd.states, state)
		}
	}
}

// UI_SHOTS=<folder> keeps a picture of every fault.
var layoutShots = os.Getenv("UI_SHOTS")

// The place of a fault as the reader sees it, the text outlined.
func (g *layoutGuard) picture(f layoutFault, n int) string {
	if layoutShots == "" || len(f.At) != 4 {
		return ""
	}
	u := g.u
	const pad = 150
	// Below the window too: the picture is of the page, not of what is in sight.
	x0, y0 := math.Max(0, f.At[0]-pad), math.Max(0, f.At[1]-pad)
	x1, y1 := math.Min(float64(g.width), f.At[2]+pad), f.At[3]+pad
	if x1-x0 < 8 || y1-y0 < 8 {
		return ""
	}
	// In a dialog the mark is fixed with it; on a page it scrolls with the page.
	var scroll []float64
	u.js(fmt.Sprintf(`((x, y, w, h) => { const d = document.createElement("div"), m = document.querySelector("dialog:modal");
  d.id = "layout-mark";
  d.style.cssText = "z-index:2147483647;pointer-events:none;outline:1px solid #f0f;width:" + w + "px;height:" + h + "px;position:" +
    (m ? "fixed" : "absolute") + ";left:" + (x + (m ? 0 : scrollX)) + "px;top:" + (y + (m ? 0 : scrollY)) + "px";
  (m || document.body).append(d); return [scrollX, scrollY]; })(%g, %g, %g, %g)`,
		f.At[0]-2, f.At[1]-2, f.At[2]-f.At[0]+4, f.At[3]-f.At[1]+4), &scroll)
	var out struct {
		Data []byte `json:"data"`
	}
	err := u.p.call(u.ctx, "Page.captureScreenshot", map[string]any{"format": "png", "captureBeyondViewport": true,
		"clip": map[string]any{"x": x0 + scroll[0], "y": y0 + scroll[1], "width": x1 - x0, "height": y1 - y0, "scale": 1}}, &out)
	u.js(`document.getElementById("layout-mark").remove()`, nil)
	if err != nil {
		u.Fatalf("the picture: %v", err)
	}
	name := fmt.Sprintf("layout-%03d-%s.png", n, f.Rule)
	os.MkdirAll(layoutShots, 0o755)
	if err := os.WriteFile(filepath.Join(layoutShots, name), out.Data, 0o644); err != nil {
		u.Fatalf("the picture: %v", err)
	}
	return name
}

func (g *layoutGuard) page(p layoutPage) {
	u := g.u
	for _, lang := range i18n.Langs {
		g.setLang(lang)
		opened := false
		for _, l := range layoutLooks {
			if l.lang != lang {
				continue
			}
			g.window(l.width, l.dark)
			if !opened {
				u.open(p.path)
				opened = true
			}
			if !g.ready(p.name, p.ready) || !g.do(p.name, p.do) || !g.ready(p.name, p.then) {
				break
			}
			g.check(p.name, p.root, p.over, false)
			if p.moved && l.width != 1920 {
				g.moved(p.name)
			}
		}
	}
}

func (g *layoutGuard) moved(name string) {
	if g.u.jsInt(fmt.Sprintf(layoutMoveJS, 137)) > 0 {
		g.check(name+", scrolled", "", "", true)
		g.u.js(fmt.Sprintf(layoutMoveJS, 0), nil)
	}
}

// Each look takes two of six size and collapse pairs, three looks of a load take all six, and the next load
// starts a row later, so every language, grouping and width meets every pair.
var layoutBoardStates = [3][2]struct {
	size   string
	folded bool
}{
	{{"s", false}, {"m", true}},
	{{"l", false}, {"s", true}},
	{{"m", false}, {"l", true}},
}

// The states are switched on the page; a reload only for language and grouping. The backlog panel is collapsed
// in half of them, and the areas are scrolled once per load.
func (g *layoutGuard) board(name, query string, lanes, cols []string) {
	u := g.u
	load := 0
	for _, lang := range i18n.Langs {
		g.setLang(lang)
		for _, mode := range lanes {
			opened, look, i := false, -1, 0
			for _, l := range layoutLooks {
				if l.lang != lang {
					continue
				}
				look++
				g.window(l.width, l.dark)
				if !opened {
					u.open("/?" + query + "&lanes=" + mode)
					opened = true
				}
				if !g.ready(name, `document.querySelectorAll(".board .card").length > 5`) {
					break
				}
				for _, st := range layoutBoardStates[(look+load)%3] {
					i++
					state := fmt.Sprintf("%s by %s, %s", name, mode, strings.ToUpper(st.size))
					if st.folded {
						state += ", collapsed"
					}
					if !g.do(state, fmt.Sprintf(`document.querySelector("button[data-size=%s]").click()`, st.size)) ||
						!g.do(state, layoutFoldJS(st.folded, cols...)) || !g.do(state, layoutFoldJS((look+i)%2 == 0, "panel:backlog")) {
						continue
					}
					g.check(state, "", "", false)
					if look == load%3 && !st.folded {
						g.moved(state)
					}
				}
			}
			load++
		}
	}
}

func (g *layoutGuard) report() {
	u := g.u
	u.Logf("layout guard: %d probes of %d texts", g.probes, g.texts)
	for i, k := range g.skips {
		if g.used[i] {
			continue
		}
		// What meets a line depends on fonts, so only the full-run machine judges the lists.
		say := u.Logf
		if os.Getenv("UI_REQUIRE_CHROME") != "" {
			say = u.Errorf
		}
		say("the line %s %s (%s) met nothing: remove it from layoutSkips or layoutOpen", k.Rule, k.Sel, k.Why)
	}
	if len(g.found) == 0 {
		return
	}
	sort.Strings(g.keys)
	var b strings.Builder
	for _, key := range g.keys {
		f := g.found[key]
		states, more := f.states, ""
		if len(states) > 3 {
			states, more = states[:3], fmt.Sprintf(" and %d more", len(states)-3)
		}
		fmt.Fprintf(&b, "%s\n    %d times: %s%s", f.layoutFault, f.n, strings.Join(states, "; "), more)
		if f.picture != "" {
			b.WriteString("; " + f.picture)
		}
		b.WriteString("\n")
	}
	u.Errorf("%d faults of place:\n%s", len(g.found), b.String())
}

// Checks where things are, not whether they are there: texts over texts, over a box edge, cut or tight,
// a page wider than its window, and things a state hides.
func TestBrowserLayoutGuard(t *testing.T) {
	uiTest(t, func(u *U) {
		w := u.layoutWorld()
		u.login()
		u.slowRefresh()
		g := newLayoutGuard(u, append(append([]layoutSkip{}, layoutSkips...), layoutOpen...))
		// Reports what was found even when a step stops the test.
		defer g.report()
		g.board("board", "project="+w.Demo+"&sprint=active", []string{"none", "epic", "assignee"},
			[]string{"ready", "in_progress", "review", "waiting_owner", "done"})
		for _, p := range layoutPages(w) {
			g.page(p)
		}
	})
}
