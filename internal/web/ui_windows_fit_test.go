//go:build ui

package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Every window, menu and popup: what it is, where it opens and the steps that open it.
// A step is a JS expression polled until true.
type fitWin struct {
	name, page, sel string
	keep            bool   // closes clean, the next window needs no reload
	when            string // JS: the window exists at this width
	steps           []string
}

var fitDialogRe = regexp.MustCompile(`<dialog[^>]*?id="([^"]+)"`)

// windows that scroll sideways on purpose
const fitScrollers = `.perm-scroll, [data-tokens-list], code, pre, .cm-scroller, .lua, .roadmap, .board`

// found and left open, each with its card
var fitOpen = map[*regexp.Regexp]string{}

func longName(n int) string {
	s := "Преобразовательно_распределительный Оптимизационно_координационный Дополнительный "
	return strings.TrimSpace(string([]rune(strings.Repeat(s, 40))[:n]))
}

const fitPrelude = `window.__c = (s) => { const e = document.querySelector(s); if (!e || e.disabled) return false; e.click(); return true; };
window.__seen = (s) => [...document.querySelectorAll(s)].some((e) => e.checkVisibility());
window.__set = (s, v) => { const e = document.querySelector(s); if (!e) return false; e.focus(); e.value = v;
  e.dispatchEvent(new Event("input", {bubbles: true})); e.dispatchEvent(new Event("change", {bubbles: true})); return true; };`

const fitCheck = `((sel, scrollers, err) => {
  const root = [...document.querySelectorAll(sel)].find((e) => e.checkVisibility());
  if (!root) return ["not open"];
  const bad = [];
  for (const p of root.querySelectorAll("[data-dialog-err]")) { p.textContent = err; p.hidden = false; }
  const nm = (n) => n.tagName.toLowerCase() + (n.id ? "#" + n.id : "") + [...n.classList].slice(0, 2).map((c) => "." + c).join("") + (n.dataset.f ? "[" + n.dataset.f + "]" : "");
  const all = [root, ...root.querySelectorAll("*")].filter((n) => n.checkVisibility() && !(n.parentElement && n !== root && n.parentElement.closest(scrollers)));
  for (const n of all) {
    if (n.matches("input, textarea, select, option, svg, svg *, .sr-only, .sr")) continue;
    const cs = getComputedStyle(n);
    if (n.clientWidth > 1 && n.scrollWidth > n.clientWidth + 1 && !n.matches(scrollers)
        && !(cs.textOverflow === "ellipsis" && n.closest("[title]"))) bad.push("sideways " + nm(n) + " " + n.scrollWidth + ">" + n.clientWidth);
  }
  const ctx = document.createElement("canvas").getContext("2d");
  for (const n of all) {
    if (n.matches("input[type=date]") && n.offsetWidth < 125) bad.push("narrow date " + n.offsetWidth);
    if (!n.matches("input[placeholder], textarea[placeholder]") || n.value) continue;
    const cs = getComputedStyle(n);
    ctx.font = cs.fontWeight + " " + cs.fontSize + " " + cs.fontFamily;
    const room = n.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    const need = ctx.measureText(n.placeholder).width;
    if (n.tagName === "INPUT" && need > room + 1) bad.push("placeholder cut " + nm(n) + "[" + n.name + "] " + Math.ceil(need) + ">" + Math.floor(room));
  }
  const r = root.getBoundingClientRect();
  if (r.left < -1 || r.right > innerWidth + 1) bad.push("leaves the screen sideways " + Math.round(r.left) + ".." + Math.round(r.right) + " of " + innerWidth);
  if (r.width === 0) bad.push("no width");
  const acts = [...root.querySelectorAll("button, a[href], [role=option], input[type=submit]")].filter((n) => n.checkVisibility() && !n.disabled);
  const last = acts[acts.length - 1];
  if (last) {
    const sc = [];
    for (let p = last.parentElement; p; p = p.parentElement) sc.push([p, p.scrollTop, p.scrollLeft]);
    last.scrollIntoView({block: "nearest", inline: "nearest"});
    const b = last.getBoundingClientRect();
    const hit = document.elementFromPoint(Math.min(b.left + b.width / 2, innerWidth - 1), b.top + b.height / 2);
    if (b.top < -1 || b.bottom > innerHeight + 1 || b.right > innerWidth + 1 || b.left < -1) bad.push("last button out of reach: " + nm(last) + " " + Math.round(b.top) + ".." + Math.round(b.bottom) + " of " + innerHeight);
    else if (!hit || !(last === hit || last.contains(hit) || hit.contains(last))) bad.push("last button covered: " + nm(last) + " by " + (hit ? nm(hit) : "nothing"));
    for (const [p, t, l] of sc) { p.scrollTop = t; p.scrollLeft = l; }
  }
  return bad;
})(%s, %s, %s)`

func (u *U) fitTry(expr string) bool {
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		var v any
		if u.evalErr("!!("+expr+")", &v) == nil && v == true {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func (u *U) fitShot(file, sel string) {
	var r struct{ X, Y, W, H float64 }
	u.js(fmt.Sprintf(`(() => { const e = [...document.querySelectorAll(%s)].find((x) => x.checkVisibility()); const b = e.getBoundingClientRect();
		return {x: Math.max(0, b.left - 8) + scrollX, y: Math.max(0, b.top - 8) + scrollY, w: Math.min(innerWidth, b.right + 8) - Math.max(0, b.left - 8),
		h: Math.min(1600, b.height + 16)}; })()`, jsq(sel)), &r)
	if r.W <= 0 || r.H <= 0 {
		return
	}
	var out struct {
		Data string `json:"data"`
	}
	ctx, cancel := context.WithTimeout(u.ctx, 10*time.Second)
	defer cancel()
	if err := u.p.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png", "captureBeyondViewport": true,
		"clip": map[string]any{"x": r.X, "y": r.Y, "width": r.W, "height": r.H, "scale": 1}}, &out); err != nil {
		u.Logf("shot %s: %v", file, err)
		return
	}
	b, _ := base64.StdEncoding.DecodeString(out.Data)
	os.WriteFile(file, b, 0o644)
}

// a new <dialog> in a template or a script must join the table
func fitListed(u *U, wins []fitWin) {
	listed := map[string]bool{}
	for _, w := range wins {
		listed[w.name] = true
	}
	files, _ := filepath.Glob("web/*.html")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			u.Fatalf("%v", err)
		}
		for _, m := range fitDialogRe.FindAllStringSubmatch(string(b), -1) {
			ids := []string{m[1]}
			if m[1] == "dlg-{{$kind}}" {
				ids = []string{"dlg-role", "dlg-group"}
			}
			for _, id := range ids {
				if !listed[id] {
					u.Errorf("%s: dialog %s is not in the table of windows", f, id)
				}
			}
		}
		if n := strings.Count(string(b), "<dialog") - len(fitDialogRe.FindAllString(string(b), -1)); n != strings.Count(string(b), "<dialog class=\"modal ask\" data-ask") {
			u.Errorf("%s: a dialog without an id", f)
		}
	}
	made := 0
	scripts, _ := filepath.Glob("web/static/*.js")
	for _, f := range scripts {
		b, _ := os.ReadFile(f)
		made += strings.Count(string(b), `mk("dialog"`) + strings.Count(string(b), `createElement("dialog")`)
	}
	if made != 3 {
		u.Errorf("scripts build %d dialogs, the table knows 3: ack-dialog (warning, refusal) and ext-dialog", made)
	}
}

type fitWorld struct {
	task, simple int64
	wf           int64
}

// users are managed from the UI session only
func (u *U) admin(method, path string, body any) {
	b, _ := json.Marshal(body)
	if got := u.send(method, path, string(b)); got[0] != '2' {
		u.Fatalf("%s %s: %s", method, path, got)
	}
}

func fitSeed(u *U) fitWorld {
	var w fitWorld
	name := func(n int) string { return longName(n) }
	tag := func(i int) string { return strings.ToLower(strings.ReplaceAll(longName(40-i), " ", "-")) }
	statuses := []workflow.WStatus{
		{Key: "new", Label: name(40), Category: "backlog", Color: "#868e96"},
		{Key: "doing", Label: name(39), Category: "active", Color: "#3b5bdb"},
		{Key: "review", Label: name(38), Category: "waiting", Color: "#b54708"},
		{Key: "done", Label: name(37), Category: "done", Color: "#2b8a3e"},
		{Key: "dropped", Label: name(36), Category: "cancelled", Color: "#adb5bd"},
	}
	var all []workflow.Transition
	for _, a := range statuses {
		for _, b := range statuses {
			if a.Key != b.Key {
				all = append(all, workflow.Transition{From: a.Key, To: b.Key})
			}
		}
	}
	w.wf = u.workflow(name(60), statuses, all)
	u.projectWithWorkflow("alpha", name(60), w.wf)
	for i := range 8 {
		u.project(fmt.Sprintf("p%d", i), name(58)+fmt.Sprint(i))
	}
	var people []string
	for i := range 6 {
		login := fmt.Sprintf("%s%d", strings.Repeat("abcdefghij", 3), i)
		u.admin("POST", "/api/v1/users", map[string]any{"username": login, "name": name(79) + fmt.Sprint(i), "password": "long-password-1"})
		people = append(people, login)
		bot := fmt.Sprintf("bot-%s-%d", strings.Repeat("abcdefghij", 4), i)
		u.admin("POST", "/api/v1/users", map[string]any{"kind": "agent", "name": bot, "display_name": name(78) + fmt.Sprint(i), "agent_role": strings.Repeat("r", 30)})
	}
	var tags []string
	for i := range 6 {
		tags = append(tags, tag(i))
	}
	epic := u.task("alpha", name(190), map[string]any{"type": "epic"})
	t := u.task("alpha", name(200), map[string]any{"parent": epic.ID, "estimate": 3, "estimate_hours": 4, "priority": "P1", "assignee": people[0],
		"tags": tags, "create_labels": true, "start_date": time.Now().Format(store.DateLayout), "due": time.Now().Format(store.DateLayout),
		"description": name(400), "refs": name(200)})
	w.task = t.ID
	other := u.task("alpha", name(199), map[string]any{"status": "doing", "assignee": people[1]})
	u.api("POST", fmt.Sprintf("/api/tasks/%d/links", t.ID), map[string]any{"type": "blocked_by", "to": other.ID}, nil)
	u.api("POST", fmt.Sprintf("/api/tasks/%d/worklog", t.ID), map[string]any{"time": "2h 10m", "comment": name(190)}, nil)
	act := u.sprint("alpha", name(60), map[string]any{"start_date": "2026-12-20", "end_date": "2027-01-03", "capacity": 20, "goal": name(200)})
	u.startSprint(act.ID)
	for i := range 5 {
		u.sprint("alpha", name(58)+fmt.Sprint(i), map[string]any{"start_date": "2027-01-10"})
	}
	u.patch(t.ID, map[string]any{"sprint": act.ID})
	u.patch(other.ID, map[string]any{"sprint": act.ID})
	for i := range 4 {
		u.api("POST", "/api/v1/projects/alpha/versions", map[string]any{"name": name(58) + fmt.Sprint(i)}, nil)
	}
	for i := range 3 {
		u.api("POST", "/api/v1/filters", map[string]any{"name": name(58) + fmt.Sprint(i), "jql": "project = alpha"}, nil)
		u.api("POST", "/api/v1/quick-filters", map[string]any{"project": "alpha", "name": name(38) + fmt.Sprint(i), "jql": "priority = P1", "description": name(190)}, nil)
	}
	u.admin("POST", "/api/v1/users/2/tokens", map[string]any{"name": name(60)})

	options := []map[string]any{}
	for i := range 10 {
		options = append(options, map[string]any{"name": name(58) + fmt.Sprint(i)})
	}
	u.admin("POST", "/api/v1/fields", map[string]any{"name": name(60), "key": "cf_long", "type": "select", "options": options})

	u.api("POST", "/api/v1/projects", map[string]any{"key": "simp", "name": name(59), "mode": "simple"}, nil)
	s := u.task("simp", name(198), map[string]any{"assignee": people[2], "tags": tags, "due": time.Now().Format(store.DateLayout), "description": name(400)})
	w.simple = s.ID
	for i := range 3 {
		u.task("simp", name(100)+fmt.Sprint(i), nil)
	}
	return w
}

func TestBrowserWindowsFit(t *testing.T) {
	shots := os.Getenv("FIT_SHOTS")
	uiTest(t, func(u *U) {
		if shots != "" {
			os.MkdirAll(shots, 0o755)
		}
		u.login()
		u.open("/inbox")
		w := fitSeed(u)
		if err := u.p.call(u.ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": fitPrelude}, nil); err != nil {
			u.Fatalf("%v", err)
		}
		u.slowRefresh()
		u.manualDialogs()

		text := longName(300)
		q := jsq(text)
		home := "/?project=alpha"
		issue := fmt.Sprintf("/browse/%d", w.task)
		sproj := "/settings/projects/alpha"
		wsp := "/settings/workspace"
		users := "/settings/users"
		perms := "/settings/permissions"
		simp := "/?project=simp"

		// a dialog opened by its button
		by := func(id, page, button string, more ...string) fitWin {
			open := fmt.Sprintf("__c(%s)", jsq(button))
			if len(more) == 0 {
				seen := jsq("#" + id + "[open]")
				open = fmt.Sprintf("__seen(%s) || (%s, __seen(%s))", seen, open, seen)
			}
			return fitWin{name: id, page: page, sel: "#" + id + "[open]", steps: append([]string{open}, more...)}
		}
		row := func(button string) string { return `#main tr[data-user] button[data-act=` + button + `]` }
		newBtn := func(kind string) string { return "[data-new=" + kind + "]" }

		wins := []fitWin{
			by("dlg-issue", home, newBtn("issue")),
			{name: "dlg-issue (all fields)", page: home, sel: "#dlg-issue[open]", steps: []string{
				`__c("[data-new=issue]")`, `(__c("#dlg-issue .yt-more"), true)`}},
			{name: "parent picker", page: home, sel: ".combo", steps: []string{`__c("[data-new=issue]")`, `(__c("#dlg-issue .yt-more"), true)`, `__c("#dlg-issue [data-create-parent]")`, `__seen(".combo [role=option]")`}},
			by("dlg-sprint", "/sprints?project=alpha", newBtn("sprint")),
			by("dlg-release", "/releases?project=alpha", newBtn("release")),
			by("dlg-filter", "/search?jql=project%20%3D%20alpha", newBtn("filter")),
			{name: "filter error", page: "/search?jql=project%20%3D%20alpha", sel: "#dlg-filter[open]", steps: []string{
				`__c("[data-new=filter]")`, `__set("#dlg-filter [name=name]", "n")`, `__set("#dlg-filter [name=jql]", "nosuchfield = 1 AND project = alpha")`,
				`__c("#dlg-filter button.primary")`, `__seen("#jql-err-dlg")`}},
			{name: "ask confirm", page: home, sel: "dialog[data-ask][open]", keep: true, steps: []string{`(void window.TB.yes(` + q + `), true)`}},
			{name: "ask text", page: home, sel: "dialog[data-ask][open]", keep: true, steps: []string{`(void window.TB.askText(` + q + `, ` + q + `), true)`}},
			{name: "ack-dialog warning", page: home, sel: "#ack-dialog .box", steps: []string{fmt.Sprintf(
				`(void window.TB.ack(() => Promise.reject(Object.assign(new Error("x"), {status: 409, data: {unmet: [{label: %[1]s, items: [%[1]s, %[1]s], field: "cf_dod"}, {label: %[1]s, items: [%[1]s], field: "ext:x"}]}}))).catch(() => {}), true)`, q)}},
			{name: "ack-dialog refusal", page: home, sel: "#ack-dialog .box", steps: []string{fmt.Sprintf(
				`(void window.TB.ack(() => Promise.reject(Object.assign(new Error("x"), {status: 409, data: {to: %[1]s, event: "move", refused: [{name: %[1]s, text: %[1]s}, {name: "n", text: %[1]s}]}}))).catch(() => {}), true)`, q)}},
			{name: "shortcuts", page: home, sel: "#keys-help .box", steps: []string{`(document.dispatchEvent(new KeyboardEvent("keydown", {key: "?", bubbles: true})), __seen("#keys-help .box"))`}},
			{name: "command", page: issue, sel: ".yt-cmd", steps: []string{`__c("[data-command-open]")`,
				`__set(".yt-cmd .yt-query input", "state ")`, `__seen(".yt-cmd .yt-pop .opt")`}},
			{name: "command preview", page: issue, sel: ".yt-cmd", steps: []string{`__c("[data-command-open]")`,
				`__set(".yt-cmd .yt-query input", "priority P0 ")`, `__seen(".yt-cmd .prev li")`}},
			{name: "menu More", page: home, sel: ".more > .menu-box", when: `__seen(".more > summary")`, steps: []string{`__c(".more > summary")`}},
			{name: "avatar menu", page: home, sel: "details.me > .menu-box", steps: []string{`__c("details.me > summary")`}},
			{name: "filters menu", page: home, sel: ".yt-filters-box", when: `__seen(".yt-filters > summary")`, steps: []string{`__c(".yt-filters > summary")`}},
			{name: "sprint picker", page: "/backlog?project=alpha", sel: ".combo", steps: []string{`__c("[data-sprint-pick]:not([data-sprint-pick=bulk])")`, `__seen(".combo [role=option]")`}},
			{name: "link picker", page: issue, sel: ".combo", steps: []string{`(document.querySelector("details.yt-add").open = true, document.querySelector("[data-link-pick]").scrollIntoView({block: "center"}), true)`, `(window.__t ??= Date.now()) + 300 < Date.now()`, `__seen(".combo [role=option]") || (__seen(".combo") || __c("[data-link-pick]"), __seen(".combo [role=option]"))`}},
			{name: "plan sprint picker", page: "/sprints/plan?project=alpha", sel: ".combo", steps: []string{`__c(".sp-panel[data-plan-side=backlog] input[type=checkbox]")`, `__c("[data-sprint-pick=plan-bulk]")`, `__seen(".combo [role=option]")`}},
			{name: "bulk bar", page: "/backlog?project=alpha", sel: ".bulk, .yt-selbar", steps: []string{`__c("#main input.pick")`}},
			{name: "bulk sprint picker", page: "/backlog?project=alpha", sel: ".combo", steps: []string{`__c("#main input.pick")`, `__c("[data-sprint-pick=bulk]")`, `__seen(".combo [role=option]")`}},
			{name: "search suggestions", page: "/search", sel: ".jql-pop", steps: []string{`__set("#main input[name=jql]", "status = ")`, `__seen(".jql-pop .opt")`}},
			{name: "search error", page: "/search", sel: ".jql-err", steps: []string{`__set("#main input[name=jql]", "nosuchfield = 1")`,
				`(document.querySelector("#main input[name=jql]").form.requestSubmit(), true)`, `__seen(".jql-err, .jql-problem")`}},
			{name: "stale mark and toast", page: home, sel: "#toast.show", steps: []string{`(window.TB.say(` + q + `, true), true)`}},
			{name: "network error", page: home, sel: "#neterr", steps: []string{`(window.fetch = () => Promise.reject(new TypeError("offline")), TBErr.fetch("/inbox").catch(() => {}), true)`, `__seen("#neterr")`}},

			by("dlg-launch", issue, "[data-launch]"),
			by("dlg-type", wsp, "[data-type-new]"),
			by("dlg-field", wsp, "[data-field-new]"),
			{name: "dlg-field (options)", page: wsp, sel: "#dlg-field[open]", steps: []string{`__c("[data-field-edit]")`, `__seen("#dlg-field [data-options] li")`}},
			by("dlg-label", wsp, newBtn("label")),
			by("dlg-workflow", wsp, newBtn("workflow")),
			by("dlg-status", wsp+fmt.Sprintf("?wf=%d", w.wf), newBtn("status")),
			{name: "dlg-wf-move", page: wsp + fmt.Sprintf("?wf=%d", w.wf), sel: "#dlg-wf-move[open]", steps: []string{
				`__c(".wf-editor [data-del='1']")`, `__c("[data-act=save-wf]")`, `__seen("#dlg-wf-move[open]")`}},
			by("dlg-project", sproj, newBtn("project")),
			by("dlg-mode", sproj, "[data-mode-set=simple]"),
			by("dlg-quick", sproj, "[data-quick-new]"),
			{name: "dlg-rights", page: sproj, sel: "#dlg-rights[open]", steps: []string{fmt.Sprintf(
				`(() => { const d = document.getElementById("dlg-rights"), l = d.querySelector("[data-rights]");
				for (let i = 0; i < 12; i++) { const b = document.createElement("div"); b.className = "rights-who"; const h = document.createElement("b"); h.textContent = %[1]s.slice(0, 80);
				const p = document.createElement("p"); p.textContent = %[1]s; b.append(h, p); l.append(b); } d.showModal(); return true; })()`, q)}},
			by("dlg-runner-new", sproj, "[data-runner-new]"),
			{name: "dlg-runner-once", page: sproj, sel: "#dlg-runner-once[open]", steps: []string{`__c("[data-runner-new]")`,
				`__set("#dlg-runner-new [name=name]", "r" + Date.now() + ` + q + `.slice(0, 40))`, `__c("#dlg-runner-new button.primary")`, `__seen("#dlg-runner-once[open]")`}},
			by("dlg-user", users, newBtn("user")),
			by("dlg-agent", users, newBtn("agent")),
			by("dlg-name", users, row("rename")),
			by("dlg-pw", users, row("reset")),
			by("dlg-identities", users, row("identities"), `__seen("#dlg-identities [data-identities] tr")`),
			by("dlg-tokens", users, row("tokens"), `__seen("#dlg-tokens [data-tokens-list] *")`),
			by("dlg-token-new", users, row("tokens"), `__c("#dlg-tokens [data-token-new]")`),
			{name: "dlg-token-once", page: users, sel: "#dlg-token-once[open]", steps: []string{`__c("` + row("tokens") + `")`, `__c("#dlg-tokens [data-token-new]")`,
				`__set("#dlg-token-new [name=name]", "t" + Date.now() + ` + q + `.slice(0, 40))`, `__c("#dlg-token-new button.primary")`, `__seen("#dlg-token-once[open]")`}},
			{name: "dlg-cleanup", page: users, sel: "#dlg-cleanup[open]", steps: []string{`__c("#main tr[data-user] [data-pick]")`, `__c("[data-cleanup=merge]")`, `__seen("#dlg-cleanup [data-preview] tr")`}},
			by("dlg-role", perms, newBtn("role")),
			by("dlg-group", perms, newBtn("group")),
			by("dlg-scheme", perms, newBtn("scheme")),
			by("dlg-rule", wsp, newBtn("rule")),
			{name: "ext-dialog", page: wsp, sel: "#ext-dialog[open]", steps: []string{fmt.Sprintf(
				`(() => { const i = document.querySelector("[data-ext-file]"); if (!i) return false; const d = new DataTransfer();
				d.items.add(new File([Uint8Array.from(atob(%q), (c) => c.charCodeAt(0))], "gate.zip"));
				i.files = d.files; i.dispatchEvent(new Event("change")); return true; })()`, base64.StdEncoding.EncodeToString(extZip(u.t, "gate", "1.0.0", byTitle))), `__seen("#ext-dialog[open]")`}},

			{name: "simple menu", page: simp, sel: "#smenu", steps: []string{`__c("[data-menu-open]")`}},
			{name: "column menu", page: simp, sel: "[data-col-pop]", steps: []string{`__c("[data-col-menu]")`}},
			{name: "dlg-column", page: simp, sel: "#dlg-column[open]", steps: []string{`__c("[data-col-menu]")`, `__c("[data-col-pop] [data-act=delete]")`}},
			{name: "card", page: simp, sel: "[data-cardwin]", steps: []string{fmt.Sprintf(`__c('.scard[data-id="%d"] .stitle')`, w.simple), `__seen("[data-cardwin]")`}},
		}
		for _, pop := range []string{"col", "more", "who", "due", "labels"} {
			wins = append(wins, fitWin{name: "card popup " + pop, page: simp, sel: `[data-cpop="` + pop + `"]`, steps: []string{
				fmt.Sprintf(`__c('.scard[data-id="%d"] .stitle')`, w.simple), `__seen("[data-cardwin]")`,
				`__seen('[data-cpop="` + pop + `"]') || (__c('[data-pop="` + pop + `"]'), __seen('[data-cpop="` + pop + `"]'))`}})
		}
		for _, field := range []string{"project", "type", "status", "priority", "sprint", "assignee", "fix_version", "parent", "estimate",
			"estimate_hours", "remaining_hours", "spent", "start_date", "due", "value", "tags"} {
			wins = append(wins, fitWin{name: "field " + field, page: issue, sel: ".yt-fields .yt-pop", steps: []string{
				`(document.querySelector(".yt-fields .yt-more, .yt-fields [data-more]")?.click(), true)`,
				`__c('.yt-fields .fr[data-field=` + field + `]')`}})
		}

		fitListed(u, wins)

		u.open(sproj)
		u.admin("PUT", "/api/v1/projects/alpha/launch", map[string]any{"enabled": true, "limit": 2})
		u.admin("POST", "/api/v1/projects/alpha/runners", map[string]any{"name": longName(60)})

		bad := map[string][]string{}
		for _, lang := range i18n.Langs {
			for _, width := range []int{1440, 1100, 768, 390} {
				u.open("/inbox")
				u.lang(lang)
				height := 800
				if width < 700 {
					height = 740
				}
				u.viewport(width, height)
				page := ""
				for _, win := range wins {
					at := fmt.Sprintf("%s %d", lang, width)
					if page != win.page {
						u.open(win.page)
						page = win.page
					}
					if shots != "" {
						f, _ := os.OpenFile(filepath.Join(shots, "progress.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
						fmt.Fprintf(f, "%s %s %s\n", time.Now().Format("15:04:05.000"), at, win.name)
						f.Close()
					}
					if win.when != "" && !u.jsBool(win.when) {
						continue
					}
					failed := ""
					for i, step := range win.steps {
						if !u.fitTry(step) {
							failed = fmt.Sprintf("did not open, step %d", i)
							break
						}
					}
					var found []string
					if failed == "" && !u.fitTry(fmt.Sprintf("__seen(%s)", jsq(win.sel))) {
						failed = "did not open"
					}
					if failed != "" {
						found = []string{failed}
					} else {
						u.js(fmt.Sprintf(fitCheck, jsq(win.sel), jsq(fitScrollers), q), &found)
						if shots != "" {
							u.fitShot(filepath.Join(shots, strings.NewReplacer(" ", "_", "(", "", ")", "").Replace(win.name)+fmt.Sprintf("-%s-%d.png", lang, width)), win.sel)
						}
					}
					if shots != "" && len(found) > 0 {
						f, _ := os.OpenFile(filepath.Join(shots, "progress.txt"), os.O_APPEND|os.O_WRONLY, 0o644)
						fmt.Fprintf(f, "   FOUND %q\n", found)
						f.Close()
					}
					for _, f := range found {
						key := win.name + ": " + f
						if !slices.Contains(bad[key], at) {
							bad[key] = append(bad[key], at)
						}
					}
					if win.keep && failed == "" {
						u.js(`document.querySelectorAll("dialog[open]").forEach((d) => d.close())`, nil)
					} else {
						page = ""
					}
				}
			}
		}
		keys := make([]string, 0, len(bad))
		for k := range bad {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			card := ""
			for open, key := range fitOpen {
				if open.MatchString(k) {
					card = key
				}
			}
			if card != "" {
				u.Logf("open, %s: %s", card, k)
				continue
			}
			u.Errorf("%s [%s]", k, strings.Join(bad[k], ", "))
		}
		u.lang("en")
		u.viewport(1440, 900)
	})
}
