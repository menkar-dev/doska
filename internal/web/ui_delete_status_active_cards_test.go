//go:build ui

package web

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
)

func (u *U) deleteStatusDelete(wf int64, key, shot string) []string {
	row := fmt.Sprintf(`[...document.querySelectorAll("[data-statuses] tr")].findIndex((r) => r.querySelector("input[data-f=key]").value === %q)`, key)
	u.login()
	u.open(fmt.Sprintf("/settings/workspace?wf=%d", wf))
	u.wait("редактор", row+` >= 0`)
	u.click(fmt.Sprintf(`[data-statuses] tr[data-i="%d"] button[data-del]`, u.jsInt(row)))
	u.click("#workflows [data-save]")
	time.Sleep(1500 * time.Millisecond)
	_, toasts, _ := u.toastLog()
	u.Logf("тосты: %+v", toasts)
	u.Logf("план на странице: %q; открытых диалогов: %d", u.jsStr(`(document.querySelector("#workflows [data-plan]") || {}).innerText || ""`), u.count("dialog[open]"))
	if dir := os.Getenv("UI_SHOTS"); dir != "" {
		u.shot(filepath.Join(dir, shot), 1440)
	}
	var bad []string
	for _, r := range toasts {
		if r.Bad {
			bad = append(bad, r.Text)
		}
	}
	return bad
}

func (u *U) deleteStatusModal(n int) {
	const modal = `(() => { const d = [...document.querySelectorAll("dialog[open]")].find((x) => x.querySelector("select")); return d ? d.innerText : ""; })()`
	txt := u.jsStr(modal)
	if txt == "" {
		u.Errorf("модалки «перенести карточки в …» нет")
	} else if !strings.Contains(txt, fmt.Sprint(n)) {
		u.Errorf("в модалке нет числа карточек %d: %q", n, txt)
	}
}

func TestBrowserDeleteStatusActiveCards(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		u.task("ds", "Card A", map[string]any{"status": "review"})
		u.task("ds", "Card B", map[string]any{"status": "review"})
		for _, e := range u.deleteStatusDelete(wf, "review", "active.png") {
			u.Errorf("ошибка вместо выбора статуса: %q", e)
		}
		u.deleteStatusModal(2)
	})
}

// In the board workflows it is todo.
func TestBrowserDeleteLastBacklogStatus(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		u.task("ds", "Card A", nil)
		u.task("ds", "Card B", nil)
		for _, e := range u.deleteStatusDelete(wf, "todo", "backlog.png") {
			u.Errorf("ошибка вместо выбора статуса: %q", e)
		}
		u.deleteStatusModal(2)
	})
}

func TestBrowserDeleteStatusArchivedCards(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		u.projectWithWorkflow("old", "Old project", wf)
		u.task("ds", "Card A", map[string]any{"status": "review"})
		u.task("ds", "Card B", map[string]any{"status": "review"})
		u.task("old", "Old card", map[string]any{"status": "review"})
		u.api("POST", "/api/projects/old/archive", map[string]any{"confirm": true}, nil)
		for _, e := range u.deleteStatusDelete(wf, "review", "archived.png") {
			u.Errorf("ошибка вместо выбора статуса: %q", e)
		}
		u.deleteStatusModal(2)
	})
}

func TestBrowserDeleteStatusREST(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		a := u.task("ds", "Card A", map[string]any{"status": "review"})
		u.task("ds", "Card B", map[string]any{"status": "review"})
		path := fmt.Sprintf("/api/v1/workflows/%d", wf)
		var cur struct {
			Statuses []map[string]any `json:"statuses"`
		}
		u.api("GET", path, nil, &cur)
		var left []map[string]any
		for _, s := range cur.Statuses {
			if s["key"] != "review" {
				left = append(left, s)
			}
		}
		body := map[string]any{"name": "Удаление статуса", "statuses": left, "transitions": []any{}}
		code, b := u.apiStatus("PUT", path, body)
		u.Logf("без mapping: %d %s", code, b)
		if code != 409 || !strings.Contains(string(b), "2") {
			u.Errorf("без mapping: %d %s, ждали 409 с числом карточек 2", code, b)
		}
		body["mapping"] = map[string]string{"review": "ready"}
		code, b = u.apiStatus("PUT", path, body)
		var plan struct {
			Moved int `json:"moved"`
		}
		json.Unmarshal(b, &plan)
		if code != 200 || plan.Moved != 2 || u.get(a.ID).Status != "ready" {
			u.Errorf("с mapping: %d %s, ждали перенос 2 карточек в ready", code, b)
		}
	})
}

const deleteStatusDlg = "#dlg-wf-move"

func (u *U) deleteStatusMoved(id int64) int {
	var d service.TaskDetailDTO
	u.api("GET", fmt.Sprintf("/api/tasks/%d", id), nil, &d)
	n := 0
	for _, e := range d.Log {
		if e.Kind == "event" && strings.Contains(e.Text, "→") && strings.Contains(e.Text, "Удаление статуса") {
			n++
		}
	}
	return n
}

func (u *U) deleteStatusFlow(wf int64) map[string]string {
	var cur struct {
		Statuses []struct{ Key, Category string } `json:"statuses"`
	}
	u.api("GET", fmt.Sprintf("/api/v1/workflows/%d", wf), nil, &cur)
	out := map[string]string{}
	for _, s := range cur.Statuses {
		out[s.Key] = s.Category
	}
	return out
}

func (u *U) deleteStatusConfirm() {
	u.click(deleteStatusDlg + " button.primary")
	u.wait("процесс сохранён", `!document.querySelector("dialog[open]") && document.querySelector("#workflows [data-state]").classList.contains("saved")`)
}

func TestBrowserDeleteStatusConfirm(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		a := u.task("ds", "Card A", map[string]any{"status": "review"})
		b := u.task("ds", "Card B", map[string]any{"status": "review"})
		for _, e := range u.deleteStatusDelete(wf, "review", "confirm.png") {
			u.Errorf("ошибка вместо выбора статуса: %q", e)
		}
		u.deleteStatusModal(2)
		if got := u.text(deleteStatusDlg + ` select[data-from="review"]`); strings.Contains(got, "Code Review") || !strings.Contains(got, "In Progress") {
			u.Errorf("выбор — из оставшихся статусов процесса, по их названиям: %q", got)
		}
		u.setValue(deleteStatusDlg+` select[data-from="review"]`, "doing")
		u.deleteStatusConfirm()
		for _, id := range []int64{a.ID, b.ID} {
			if st, n := u.get(id).Status, u.deleteStatusMoved(id); st != "doing" || n != 1 {
				u.Errorf("карточка %d: статус %q, событий переноса %d; ждали doing и одно событие", id, st, n)
			}
		}
		if _, ok := u.deleteStatusFlow(wf)["review"]; ok {
			u.Errorf("статус review не удалён")
		}
	})
}

func TestBrowserDeleteStatusCancel(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		a := u.task("ds", "Card A", map[string]any{"status": "review"})
		u.deleteStatusDelete(wf, "review", "cancel.png")
		u.deleteStatusModal(1)
		u.click(deleteStatusDlg + " [data-dialog-close]")
		u.wait("модалка закрыта", `!document.querySelector("dialog[open]")`)
		time.Sleep(500 * time.Millisecond)
		if st, n := u.get(a.ID).Status, u.deleteStatusMoved(a.ID); st != "review" || n != 0 {
			u.Errorf("после отмены: статус %q, событий переноса %d", st, n)
		}
		if _, ok := u.deleteStatusFlow(wf)["review"]; !ok {
			u.Errorf("после отмены статус review удалён")
		}
	})
}

func TestBrowserDeleteEmptyStatus(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		a := u.task("ds", "Card A", map[string]any{"status": "review"})
		for _, e := range u.deleteStatusDelete(wf, "doing", "empty.png") {
			u.Errorf("ошибка при удалении пустого статуса: %q", e)
		}
		if n := u.count("dialog[open]"); n != 0 {
			u.Errorf("для пустого статуса открыта модалка")
		}
		u.wait("процесс сохранён", `document.querySelector("#workflows [data-state]").classList.contains("saved")`)
		if _, ok := u.deleteStatusFlow(wf)["doing"]; ok {
			u.Errorf("пустой статус doing не удалён")
		}
		if st, n := u.get(a.ID).Status, u.deleteStatusMoved(a.ID); st != "review" || n != 0 {
			u.Errorf("чужая карточка: статус %q, событий переноса %d", st, n)
		}
	})
}

func TestBrowserDeleteLastBacklogConfirm(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		a := u.task("ds", "Card A", nil)
		u.deleteStatusDelete(wf, "todo", "backlog-choice.png")
		if u.count(deleteStatusDlg+" select[data-backlog]") != 1 {
			u.Fatalf("в модалке нет выбора статуса для новых карточек")
		}
		u.setValue(deleteStatusDlg+` select[data-from="todo"]`, "ready")
		u.setValue(deleteStatusDlg+" select[data-backlog]", "ready")
		u.deleteStatusConfirm()
		flow := u.deleteStatusFlow(wf)
		if _, ok := flow["todo"]; ok || flow["ready"] != "backlog" {
			u.Errorf("процесс после сохранения: %v; ждали без todo и ready в категории backlog", flow)
		}
		if st, n := u.get(a.ID).Status, u.deleteStatusMoved(a.ID); st != "ready" || n != 1 {
			u.Errorf("карточка: статус %q, событий переноса %d", st, n)
		}
		if st := u.task("ds", "Card C", nil).Status; st != "ready" {
			u.Errorf("новая карточка попала в %q, ждали ready", st)
		}
	})
}

// The number of archived ones is named separately.
func TestBrowserDeleteTwoStatuses(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		u.projectWithWorkflow("old", "Old project", wf)
		a := u.task("ds", "Card A", map[string]any{"status": "review"})
		b := u.task("ds", "Card B", map[string]any{"status": "ready"})
		old := u.task("old", "Old card", map[string]any{"status": "review"})
		u.api("POST", "/api/projects/old/archive", map[string]any{"confirm": true}, nil)
		u.login()
		u.open(fmt.Sprintf("/settings/workspace?wf=%d", wf))
		for _, key := range []string{"ready", "review"} {
			row := fmt.Sprintf(`[...document.querySelectorAll("[data-statuses] tr")].findIndex((r) => r.querySelector("input[data-f=key]").value === %q)`, key)
			u.wait("редактор", row+` >= 0`)
			u.click(fmt.Sprintf(`[data-statuses] tr[data-i="%d"] button[data-del]`, u.jsInt(row)))
		}
		u.click("#workflows [data-save]")
		u.wait("модалка", `!!document.querySelector("dialog[open] select[data-from]")`)
		if dir := os.Getenv("UI_SHOTS"); dir != "" {
			u.shot(filepath.Join(dir, "two.png"), 1440)
		}
		if n := u.count(deleteStatusDlg + " select[data-from]"); n != 2 {
			u.Fatalf("выборов в модалке %d, ждали по одному на статус", n)
		}
		u.setValue(deleteStatusDlg+` select[data-from="ready"]`, "todo")
		u.setValue(deleteStatusDlg+` select[data-from="review"]`, "doing")
		u.deleteStatusConfirm()
		if sa, sb, so := u.get(a.ID).Status, u.get(b.ID).Status, u.get(old.ID).Status; sa != "doing" || sb != "todo" || so != "doing" {
			u.Errorf("после переноса: A в %q, B в %q, архивная в %q", sa, sb, so)
		}
		if n := u.deleteStatusMoved(old.ID); n != 1 {
			u.Errorf("событий переноса у архивной карточки: %d", n)
		}
	})
}

func TestBrowserDeleteStatusConflict(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		a := u.task("ds", "Card A", nil)
		b := u.task("ds", "Card B", map[string]any{"status": "doing"})
		u.login()
		u.open(fmt.Sprintf("/settings/workspace?wf=%d", wf))
		for _, key := range []string{"todo", "review"} {
			row := fmt.Sprintf(`[...document.querySelectorAll("[data-statuses] tr")].findIndex((r) => r.querySelector("input[data-f=key]").value === %q)`, key)
			u.wait("редактор", row+` >= 0`)
			u.click(fmt.Sprintf(`[data-statuses] tr[data-i="%d"] button[data-del]`, u.jsInt(row)))
		}
		u.click("#workflows [data-save]")
		u.wait("модалка", `!!document.querySelector("dialog[open] select[data-from]")`)
		if got := u.text(deleteStatusDlg + " select[data-backlog]"); strings.Contains(got, "Done") {
			u.Errorf("закрытый статус предложен для новых карточек: %q", got)
		}
		u.setValue(deleteStatusDlg+` select[data-from="todo"]`, "ready")
		u.setValue(deleteStatusDlg+" select[data-backlog]", "ready")
		u.api("PATCH", fmt.Sprintf("/api/v1/issues/%d", b.ID), map[string]any{"status": "review", "author": "test"}, nil)
		u.click(deleteStatusDlg + " button.primary")
		u.wait("диалог спросил о втором статусе", `!!document.querySelector("dialog[open] select[data-from=review]")`)
		if got := u.jsInt(`+(document.querySelector("dialog[open] select[data-backlog]")?.value === "ready")`); got != 1 {
			u.Fatalf("после отказа пропал выбор статуса для новых карточек")
		}
		u.setValue(deleteStatusDlg+` select[data-from="review"]`, "doing")
		u.deleteStatusConfirm()
		if sa, sb := u.get(a.ID).Status, u.get(b.ID).Status; sa != "ready" || sb != "doing" {
			u.Errorf("после переноса: A в %q, B в %q", sa, sb)
		}
	})
}
