//go:build ui

package web

import (
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

// DOSKA-248: ключ статуса правится прямо в редакторе процесса: предпросмотр показывает переименование без переезда
// карточек, после сохранения карточка стоит в том же статусе под новым ключом.
func TestBrowserSettingsStatusKeyRenameDOSKA248(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Rename248", laneStatuses, []workflow.Transition(nil))
		u.projectWithWorkflow("r248", "R248", wf)
		card := u.task("r248", "Stays put", map[string]any{"status": "doing"})
		u.login()
		u.open(fmt.Sprintf("/settings/workspace?wf=%d", wf))
		u.wait("редактор", `document.querySelectorAll("[data-statuses] tr").length > 0`)
		row := `[data-statuses] tr[data-i="` + fmt.Sprint(u.jsInt(`[...document.querySelectorAll("[data-statuses] tr")].findIndex((r) => r.querySelector("input[data-f=key]").value === "doing")`)) + `"]`
		u.fill(row+` input[data-f=key]`, "in_work")
		u.click(`#workflows [data-act=preview-wf]`)
		u.wait("предпросмотр", `document.querySelector("#workflows [data-plan]").textContent.includes("in_work")`)
		if txt := u.text(`#workflows [data-plan]`); !strings.Contains(txt, "doing") || u.count(`#workflows [data-plan] tbody tr`) != 0 {
			t.Fatalf("предпросмотр: %q, строк переезда %d", txt, u.count(`#workflows [data-plan] tbody tr`))
		}
		if got := u.get(card.ID); got.Status != "doing" {
			t.Fatalf("предпросмотр ничего не пишет: %q", got.Status)
		}
		u.click("#workflows [data-save]")
		u.waitToast("Workflow saved", false)
		if got := u.get(card.ID); got.Status != "in_work" {
			t.Fatalf("после сохранения статус %q", got.Status)
		}
		u.wait("редактор перечитан", `[...document.querySelectorAll("[data-statuses] input[data-f=key]")].some((i) => i.value === "in_work")`)
		if u.jsBool(`[...document.querySelectorAll("[data-statuses] input[data-f=key]")].some((i) => i.value === "doing")`) {
			t.Fatal("прежний ключ остался в редакторе")
		}
		if n := u.jsInt(`Number([...document.querySelectorAll("[data-statuses] tr")].find((r) => r.querySelector("input[data-f=key]").value === "in_work").children[7].textContent)`); n != 1 {
			t.Fatalf("карточек в переименованном статусе %d", n)
		}
	})
}
