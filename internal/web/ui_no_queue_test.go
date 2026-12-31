//go:build ui

package web

import (
	"fmt"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/workflow"
)

// The workflow has no queue: To Do on the board of a sprint is the sprint's queue. "+" there adds to the sprint,
// and a card dragged back to it stays in the sprint.
func TestBrowserNoQueueToDoOfASprint(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Flat", []workflow.WStatus{
			{Key: "to_do", Label: "To Do", Category: "backlog", Color: "#868e96"},
			{Key: "doing", Label: "In Progress", Category: "active", Color: "#3b5bdb"},
			{Key: "done", Label: "Done", Category: "done", Color: "#2b8a3e"},
		}, []workflow.Transition{{From: "to_do", To: "doing"}, {From: "doing", To: "to_do"}, {From: "doing", To: "done"}})
		u.projectWithWorkflow("nq", "No queue", wf)
		sp := u.sprint("", "Sprint N", nil)
		u.startSprint(sp.ID)
		u.login()
		u.open("/?project=nq")

		inToDo := func(n int) string {
			return fmt.Sprintf(`document.querySelectorAll('.board .col[data-drop-status="to_do"] article.card').length === %d`, n)
		}
		add := func(title string, cards int) {
			u.clickUntil(`[data-new=issue][data-status=to_do]`, "the form", `document.querySelector("#dlg-issue").open`)
			if got := u.jsStr(`document.querySelector("#dlg-issue select[name=sprint]").selectedOptions[0].dataset.id || ""`); got != id(sp.ID) {
				u.Errorf("%s: the sprint in the form is %q", title, got)
			}
			u.fill("#dlg-issue input[name=title]", title)
			u.key("Enter")
			u.wait("created", `!document.querySelector("#dlg-issue").open`)
			u.wait(title+" is in To Do", inToDo(cards))
		}
		// the sprint is empty, and its queue is on the board all the same
		add("The first one", 1)
		add("The second one", 2)

		var list struct {
			Items []service.TaskDTO `json:"items"`
		}
		u.api("GET", "/api/tasks?project=nq", nil, &list)
		if len(list.Items) != 2 {
			u.Fatalf("issues: %+v", list.Items)
		}
		for _, x := range list.Items {
			if x.Status != "to_do" || x.SprintName != "Sprint N" {
				u.Errorf("%s is %s in the sprint %q", x.Title, x.Status, x.SprintName)
			}
		}

		card := list.Items[0].ID
		drag := func(col string) {
			var accepted bool
			u.js(fmt.Sprintf(`((src, dst) => {
  const card = document.querySelector(src), col = document.querySelector(dst), dt = new DataTransfer();
  const fire = (el, type) => { const ev = new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: dt}); el.dispatchEvent(ev); return ev.defaultPrevented; };
  fire(card, "dragstart");
  const ok = fire(col, "dragover"); if (ok) fire(col, "drop"); fire(card, "dragend");
  return ok; })(%s, %s)`, jsq(cardSel(card)), jsq(`.board .col[data-drop-status="`+col+`"]`)), &accepted)
			if !accepted {
				u.Fatalf("the column %s does not take the card", col)
			}
			u.wait("the card is in "+col, u.inCol(card, col))
		}
		drag("doing")
		drag("to_do")
		if got := u.get(card); got.Status != "to_do" || got.SprintName != "Sprint N" {
			u.Errorf("dragged back: %s in the sprint %q", got.Status, got.SprintName)
		}
		if n := u.count(".yt-bl-row"); n != 0 {
			u.Errorf("rows in the backlog panel: %d", n)
		}
	})
}
