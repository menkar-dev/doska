//go:build ui

package main

import (
	"fmt"
	"strings"
	"testing"
)

// DOSKA-62: дорожки по эпику и исполнителю. Режим — в адресе и localStorage,
// «Uncategorized cards» внизу, дорожка сворачивается, «+ Add card» создаёт
// задачу с родителем-эпиком.
func TestBrowserBoardSwimlanesEpicDOSKA62(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Дорожки", laneStatuses, nil)
		u.projectWithWorkflow("lanes", "Lanes", wf)
		epic := u.task("lanes", "Wishlist and rewards", map[string]any{"type": "epic"})
		a := u.task("lanes", "Endpoints", map[string]any{"parent": epic.ID, "status": "ready", "estimate": 3, "assignee": "claude"})
		b := u.task("lanes", "Push", map[string]any{"parent": epic.ID, "status": "doing", "estimate": 2})
		lone := u.task("lanes", "No epic card", map[string]any{"status": "ready", "estimate": 1})
		u.login()
		u.open("/?project=lanes&sprint=")
		u.wait("доска", u.inCol(a.ID, "ready"))
		if n := u.count(".yt-lane"); n != 0 {
			u.Errorf("без дорожек заголовков быть не должно: %d", n)
		}

		// None → Epic: режим в адресе, дорожки на месте.
		u.nav(func() { u.click(`.yt-seg a[data-lanes="epic"]`) })
		if !strings.Contains(u.url(), "lanes=epic") {
			u.Errorf("режим не в адресе: %s", u.url())
		}
		if n := u.count(".yt-lane"); n != 2 {
			u.Fatalf("дорожек %d, ждали 2 (эпик и Uncategorized cards)", n)
		}
		head := u.text(".yt-lane")
		for _, want := range []string{epic.Handle(), "Wishlist and rewards", "2 cards", "5 SP"} {
			if !strings.Contains(head, want) {
				u.Errorf("заголовок дорожки эпика %q без %q", head, want)
			}
		}
		if !strings.Contains(u.text(`.yt-lane[data-lane="uncat"]`), "Uncategorized cards") {
			u.Errorf("последняя дорожка не «Uncategorized cards»: %q", u.text(`.yt-lane[data-lane="uncat"]`))
		}
		lane := fmt.Sprintf(`.col[data-lane="e%d"]`, epic.ID)
		if u.count(lane+` article.card[data-id="`+id(a.ID)+`"]`) != 1 || u.count(lane+` article.card[data-id="`+id(b.ID)+`"]`) != 1 ||
			u.count(`.col[data-lane="uncat"] article.card[data-id="`+id(lone.ID)+`"]`) != 1 {
			u.Errorf("карточки разложены по дорожкам неверно")
		}
		if v := u.jsStr(`localStorage.getItem("tb.board.lanes")`); v != "epic" {
			u.Errorf("выбор не запомнен: %q", v)
		}

		// Сворачивание дорожки.
		u.clickJS(fmt.Sprintf(`[data-lane-toggle="e%d"]`, epic.ID))
		u.wait("дорожка свёрнута", fmt.Sprintf(`document.querySelector('%s').offsetParent === null`, lane))
		u.clickJS(fmt.Sprintf(`[data-lane-toggle="e%d"]`, epic.ID))
		u.wait("дорожка развёрнута", fmt.Sprintf(`document.querySelector('%s').offsetParent !== null`, lane))

		// «+ Add card» — родитель эпик.
		u.clickJS(fmt.Sprintf(`.yt-lane[data-lane="e%d"] [data-add-card]`, epic.ID))
		u.wait("форма раскрыта", `document.querySelector("details.yt-new").open`)
		if v := u.jsStr(`document.querySelector("[data-card-parent]").value`); v != id(epic.ID) {
			u.Errorf("родитель в форме %q, ждали %d", v, epic.ID)
		}
		u.fill("details.yt-new input[name=title]", "Card from the lane")
		u.click("details.yt-new form button")
		u.waitToast("Created", false)
		var list struct{ Tasks []Task }
		u.api("GET", "/api/tasks?parent="+id(epic.ID), nil, &list)
		found := false
		for _, t := range list.Tasks {
			found = found || t.Title == "Card from the lane"
		}
		if !found {
			u.Errorf("«Card from the lane» не стала дочерней эпика")
		}

		// Assignee: дорожка исполнителя, «Unassigned» внизу; выбор помнится (кука, её читает сервер)
		// при открытии доски без параметра.
		u.nav(func() { u.click(`.yt-seg a[data-lanes="assignee"]`) })
		if !strings.Contains(u.text(".yt-lane"), "claude") || !strings.Contains(u.text(`.yt-lane[data-lane="uncat"]`), "Unassigned") {
			u.Errorf("дорожки исполнителей: %q … %q", u.text(".yt-lane"), u.text(`.yt-lane[data-lane="uncat"]`))
		}
		u.open("/?project=lanes&sprint=")
		u.wait("режим восстановлен кукой без редиректа", `document.querySelector(".board").dataset.lanes === "assignee" && !location.search.includes("lanes=")`)
	})
}
