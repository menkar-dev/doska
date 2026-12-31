//go:build ui

package web

import (
	"fmt"
	"strings"
	"testing"
)

func TestBrowserCalmCards(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Calm", laneStatuses, nil)
		u.projectWithWorkflow("calm", "Calm", wf)
		long := strings.Repeat("MMMM ", 39)
		urgent := u.task("calm", long, map[string]any{"status": "ready", "priority": 1, "due": "2020-01-02"})
		usual := u.task("calm", "Usual", map[string]any{"status": "ready", "priority": 2})
		blocked := u.task("calm", "Blocked", map[string]any{"status": "ready", "priority": 3, "blocked_by": []int64{usual.ID}})
		for _, st := range []string{"doing", "review", "done"} {
			u.task("calm", "Keeps "+st+" open", map[string]any{"status": st})
		}
		u.login()
		u.open("/?project=calm&sprint=")
		u.wait("board", u.inCol(urgent.ID, "ready"))

		if u.count(cardSel(urgent.ID)+" .prio.p1") != 1 || u.count(cardSel(usual.ID)+" .prio")+u.count(cardSel(blocked.ID)+" .prio") != 0 {
			u.Errorf("only P0 and P1 are marked")
		}
		colour := func(sel, prop string) string {
			return u.jsStr(fmt.Sprintf(`getComputedStyle(document.querySelector(%s)).%s`, jsq(sel), prop))
		}
		red := colour(cardSel(urgent.ID)+" .due.overdue", "backgroundColor")
		if red == "rgba(0, 0, 0, 0)" {
			u.Errorf("an overdue date is not red")
		}
		if u.count(cardSel(blocked.ID)+" .blockers .ic") != 1 {
			u.Errorf("no blocked line")
		}
		if got := colour(cardSel(urgent.ID)+" .title", "webkitLineClamp"); got != "3" {
			u.Errorf("title lines: %s", got)
		}
		height := func(sel string) int {
			return u.jsInt(fmt.Sprintf(`Math.round(document.querySelector(%s).getBoundingClientRect().height)`, jsq(sel)))
		}
		m := height(cardSel(urgent.ID))
		u.click(`.yt-size button[data-size="s"]`)
		if height(cardSel(urgent.ID)) >= m || height(cardSel(blocked.ID)+" .blockers") != 0 {
			u.Errorf("S is not smaller")
		}
		u.click(`button[data-size="l"]`)
		if height(cardSel(urgent.ID)) <= m {
			u.Errorf("L does not show the whole title")
		}
	})
}

func TestBrowserEmptyColumnStrip(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Strips", laneStatuses, nil)
		u.projectWithWorkflow("strips", "Strips", wf)
		a := u.task("strips", "Moves by drag", map[string]any{"status": "ready"})
		b := u.task("strips", "Moves by the list", map[string]any{"status": "ready"})
		u.login()
		u.open("/?project=strips&sprint=")
		u.wait("board", u.inCol(a.ID, "ready"))
		width := func(col string) int {
			return u.jsInt(fmt.Sprintf(`Math.round(document.querySelector('.board .colh[data-col="%s"]').getBoundingClientRect().width)`, col))
		}
		strip := func(col string) bool { return width(col) <= 40 }
		if !strip("doing") || !strip("review") || strip("ready") {
			u.Fatalf("strips: doing %d, review %d, ready %d", width("doing"), width("review"), width("ready"))
		}

		// over the strip the column opens, a drag that is given up closes it
		over := fmt.Sprintf(`((src) => { const c = document.querySelector(src), dt = new DataTransfer();
  window.__dt = dt;
  c.dispatchEvent(new DragEvent("dragstart", {bubbles: true, cancelable: true, dataTransfer: dt}));
  document.querySelector('.board .col[data-drop-status="doing"]').dispatchEvent(new DragEvent("dragover", {bubbles: true, cancelable: true, dataTransfer: dt}));
  return true; })(%s)`, jsq(cardSel(a.ID)))
		u.jsBool(over)
		if strip("doing") || !strip("review") {
			u.Errorf("under a dragged card: doing %d, review %d", width("doing"), width("review"))
		}
		u.jsBool(fmt.Sprintf(`!document.querySelector(%s).dispatchEvent(new DragEvent("dragend", {bubbles: true, dataTransfer: window.__dt})) || true`, jsq(cardSel(a.ID))))
		if !strip("doing") {
			u.Errorf("the strip stayed open: %d", width("doing"))
		}

		if r := u.drag(a.ID, "doing"); !r.Accepted {
			u.Fatalf("the strip refused the card: %+v", r)
		}
		u.wait("moved by drag", u.inCol(a.ID, "doing"))
		u.wait("the column is open", `!document.querySelector('.board .colh[data-col="doing"]').hasAttribute("data-empty")`)

		u.jsBool(fmt.Sprintf(`((s) => { s.value = "review"; s.dispatchEvent(new Event("change", {bubbles: true})); return true; })(document.querySelector('select[data-status-of="%d"]'))`, b.ID))
		u.wait("moved by the list", u.inCol(b.ID, "review"))
		if strip("review") {
			u.Errorf("review has a card and is %d wide", width("review"))
		}

		// a strip opens by hand and closes again
		u.clickJS(`.board .colh[data-col="ready"] .vt`)
		u.wait("opened", `!document.querySelector('.board .colh[data-col="ready"]').classList.contains("collapsed")`)
		u.open("/?project=strips&sprint=")
		u.wait("board again", u.inCol(b.ID, "review"))
		if strip("ready") || width("ready") == 0 {
			u.Errorf("the opened column folds on a reload: %d", width("ready"))
		}
		u.clickJS(`.board .colh[data-col="ready"] .cc`)
		u.wait("closed", `document.querySelector('.board .colh[data-col="ready"]').classList.contains("collapsed")`)
		if v := u.jsStr(`localStorage.getItem("tb.board.cols") || ""`); v != "" {
			u.Errorf("an empty column is remembered as collapsed: %q", v)
		}
	})
}

func TestBrowserOverWIPStaysRed(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("WIP", laneStatuses, nil)
		u.projectWithWorkflow("wip", "WIP", wf)
		for _, n := range []string{"one", "two"} {
			u.task("wip", n, map[string]any{"status": "doing"})
		}
		u.login()
		u.open("/?project=wip&sprint=")
		u.wait("over", `!!document.querySelector('.board .colh.over[data-col="doing"] .n')`)
		if !u.jsBool(`getComputedStyle(document.querySelector('.colh.over')).backgroundColor !== getComputedStyle(document.querySelector('.board .colh:not(.over)[data-col="ready"]')).backgroundColor`) {
			u.Errorf("an exceeded limit is not red")
		}
	})
}
