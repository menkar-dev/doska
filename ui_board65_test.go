//go:build ui

package main

import (
	"fmt"
	"strings"
	"testing"
)

// DOSKA-65: панель бэклога слева. Строку можно тянуть в колонку — задача уходит
// в спринт с этим статусом; отказ сервера виден, состав не меняется; панель
// прячется и это помнится; выбор карточек даёт панель действий.
func TestBrowserBoardBacklogDragInDOSKA65(t *testing.T) {
	uiTest(t, func(u *U) {
		tr := []Transition{{"todo", "ready"}, {"ready", "doing"}, {"doing", "review"}, {"review", "done"}, {"doing", "ready"}}
		wf := u.workflow("Панель", laneStatuses, tr)
		u.projectWithWorkflow("bl", "Backlog panel", wf)
		sp := u.sprint("", "Sprint P", nil)
		u.startSprint(sp.ID)
		onBoard := u.task("bl", "On the board", map[string]any{"sprint": id(sp.ID), "status": "ready"})
		toReady := u.task("bl", "To ToDo", nil)
		toDoing := u.task("bl", "To In Progress", nil)
		toDone := u.task("bl", "To Done refused", nil)
		u.login()
		u.open("/?project=bl")
		u.wait("доска спринта", u.inCol(onBoard.ID, "ready"))
		if n := u.count(".yt-bl-row"); n != 3 {
			u.Fatalf("строк в панели бэклога %d, ждали 3", n)
		}
		if !strings.Contains(u.text(".yt-backlog h2"), "3 issues") {
			u.Errorf("шапка панели: %q", u.text(".yt-backlog h2"))
		}
		rowDrag := func(taskID int64, col string) (accepted bool) {
			var r struct{ Accepted bool }
			u.js(fmt.Sprintf(`((src, dst) => {
  const row = document.querySelector(src), col = document.querySelector(dst);
  const dt = new DataTransfer();
  const fire = (el, type) => { const ev = new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: dt}); el.dispatchEvent(ev); return ev.defaultPrevented; };
  fire(row, "dragstart"); fire(col, "dragenter");
  const accepted = fire(col, "dragover"); if (accepted) fire(col, "drop"); fire(row, "dragend");
  return {Accepted: accepted}; })(%s, %s)`, jsq(fmt.Sprintf(`.yt-bl-row[data-id="%d"]`, taskID)), jsq(`.col[data-drop-status="`+col+`"]`)), &r)
			return r.Accepted
		}
		if !rowDrag(toReady.ID, "ready") {
			u.Fatalf("колонка To Do не приняла строку бэклога")
		}
		u.wait("в спринте, To Do", u.inCol(toReady.ID, "ready"))
		if got := u.get(toReady.ID); got.SprintName != "Sprint P" || got.Status != "ready" {
			u.Errorf("после сброса в To Do: спринт %q, статус %q", got.SprintName, got.Status)
		}
		u.waitToast(toReady.Handle()+" added to Sprint P", false)
		if !rowDrag(toDoing.ID, "doing") {
			u.Fatalf("колонка In Progress не приняла строку бэклога")
		}
		u.waitToast(toDoing.Handle()+" added to Sprint P", false)
		u.wait("в спринте, In Progress", u.inCol(toDoing.ID, "doing"))
		// Отказ: из To Do в Done перехода нет. Задача остаётся в спринте в To Do,
		// причину видно тостом.
		rowDrag(toDone.ID, "done")
		u.waitToast("cannot go to that column", true)
		if got := u.get(toDone.ID); got.Status != "ready" {
			u.Errorf("после отказа статус %q, ждали ready (в спринте, To Do)", got.Status)
		}

		// Выбор карточки: панель действий, Esc снимает.
		if u.jsBool(`!document.querySelector("[data-board-bar]").hidden`) {
			u.Errorf("панель выбора видна без выбора")
		}
		u.clickJS(fmt.Sprintf(`.card[data-id="%d"] input.csel`, onBoard.ID))
		u.wait("панель выбора", `!document.querySelector("[data-board-bar]").hidden`)
		if !strings.Contains(u.text("[data-board-count]"), "1 selected") {
			u.Errorf("панель выбора: %q", u.text("[data-board-count]"))
		}
		u.key("Escape")
		u.wait("выбор снят", `document.querySelector("[data-board-bar]").hidden`)
		u.clickJS(fmt.Sprintf(`.card[data-id="%d"] input.csel`, onBoard.ID))
		u.clickJS(`[data-board-assign]`)
		u.waitToast("Assigned", false)
		if got := u.get(onBoard.ID); got.Assignee != owner {
			u.Errorf("«Assign to me»: исполнитель %q", got.Assignee)
		}

		// Панель прячется кнопкой и запоминает это.
		u.click("[data-backlog-toggle]")
		u.wait("панель скрыта", `document.querySelector(".yt-wrap").classList.contains("nobacklog")`)
		u.open("/?project=bl")
		u.wait("скрыта после перезагрузки", `document.querySelector(".yt-wrap").classList.contains("nobacklog")`)
		if u.jsBool(`document.querySelector(".yt-backlog").offsetParent !== null`) {
			u.Errorf("панель видна при nobacklog")
		}
	})
}
