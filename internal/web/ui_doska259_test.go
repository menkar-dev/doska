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
)

// doska259Delete убирает строку статуса key в редакторе процесса и нажимает «Сохранить»; возвращает тосты-ошибки.
func (u *U) doska259Delete(wf int64, key, shot string) []string {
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
	if dir := os.Getenv("DOSKA259_SHOTS"); dir != "" {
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

// doska259Modal — после удаления статуса с карточками открыта модалка с их числом и выбором статуса.
func (u *U) doska259Modal(n int) {
	const modal = `(() => { const d = [...document.querySelectorAll("dialog[open]")].find((x) => x.querySelector("select")); return d ? d.innerText : ""; })()`
	txt := u.jsStr(modal)
	if txt == "" {
		u.Errorf("модалки «перенести карточки в …» нет")
	} else if !strings.Contains(txt, fmt.Sprint(n)) {
		u.Errorf("в модалке нет числа карточек %d: %q", n, txt)
	}
}

// DOSKA-259: карточки статуса — в действующем проекте. Ждём модалку переноса без ошибки.
func TestBrowserDeleteStatusActiveCardsDOSKA259(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		u.task("ds", "Card A", map[string]any{"status": "review"})
		u.task("ds", "Card B", map[string]any{"status": "review"})
		for _, e := range u.doska259Delete(wf, "review", "active.png") {
			u.Errorf("ошибка вместо выбора статуса: %q", e)
		}
		u.doska259Modal(2)
	})
}

// DOSKA-259: удаляется единственный статус категории backlog (в процессах доски это todo) с карточками —
// отказ err.wf.need_backlog приходит уже на предпросмотре, выбора статуса нет.
func TestBrowserDeleteLastBacklogStatusDOSKA259(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		u.task("ds", "Card A", nil)
		u.task("ds", "Card B", nil)
		for _, e := range u.doska259Delete(wf, "todo", "backlog.png") {
			u.Errorf("ошибка вместо выбора статуса: %q", e)
		}
		u.doska259Modal(2)
	})
}

// DOSKA-259: на том же процессе есть архивный проект с карточкой в удаляемом статусе — сервер отказывает
// уже на предпросмотре, и перенести карточки действующего проекта тоже нельзя.
func TestBrowserDeleteStatusArchivedCardsDOSKA259(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Удаление статуса", laneStatuses, nil)
		u.projectWithWorkflow("ds", "Delete status", wf)
		u.projectWithWorkflow("old", "Old project", wf)
		u.task("ds", "Card A", map[string]any{"status": "review"})
		u.task("ds", "Card B", map[string]any{"status": "review"})
		u.task("old", "Old card", map[string]any{"status": "review"})
		u.api("POST", "/api/projects/old/archive", map[string]any{"confirm": true}, nil)
		for _, e := range u.doska259Delete(wf, "review", "archived.png") {
			u.Errorf("ошибка вместо выбора статуса: %q", e)
		}
		u.doska259Modal(2)
	})
}

// DOSKA-259, REST: удаление статуса с карточками без mapping — 409 с их числом, с mapping — перенос.
func TestBrowserDeleteStatusRESTDOSKA259(t *testing.T) {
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
