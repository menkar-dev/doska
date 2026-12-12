//go:build ui

package web

import (
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

// Отказ сервера в переходе показывается тостом на языке интерфейса: под ru — по-русски, с кодом ключа в ответе.
func TestBrowserRefusedMoveIsRussianDOSKA164(t *testing.T) {
	uiTest(t, func(u *U) {
		tr := []workflow.Transition{{From: "todo", To: "ready"}, {From: "ready", To: "doing"}, {From: "doing", To: "review"}, {From: "review", To: "done"}}
		wf := u.workflow("Строгий", laneStatuses, tr)
		u.projectWithWorkflow("lg", "Lang", wf)
		task := u.task("lg", "Refused", nil)
		u.login()
		u.open("/t/" + id(task.ID))
		u.nav(func() { u.click("form.lang button") })
		if lang := u.jsStr(`document.documentElement.lang`); lang != "ru" {
			u.Fatalf("lang=%q, ждали ru", lang)
		}
		u.js(fmt.Sprintf(`TB.run(TB.api("PATCH", "/api/tasks/%d", {status: "done"}))`, task.ID), nil)
		u.waitToast("не разрешает переход", true)
		if tt := u.toast(); strings.Contains(tt, "does not allow") || !strings.Contains(tt, "Строгий") {
			u.Errorf("тост отказа: %q", tt)
		}
		if got := u.get(task.ID); got.Status != "todo" {
			u.Errorf("после отказа статус %q", got.Status)
		}
	})
}
