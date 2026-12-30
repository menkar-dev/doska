//go:build ui

package web

import (
	"strings"
	"testing"
)

func TestBrowserDashboardAndBacklogSummaryLayout(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("lb", "Pedal rental")
		u.task("lb", "Waits for a word", map[string]any{"status": "waiting_owner", "assignee": "owner"})
		u.task("lb", "In the backlog", map[string]any{"estimate": 3})
		u.login()
		u.viewport(1440, 900)
		u.open("/dashboard")
		// a title on a heading of a renamed person used to glue itself to the tag name
		if got := u.jsStr(`[...document.querySelectorAll(".report h2")].length + " " + new Set([...document.querySelectorAll(".report h2")].map((h) => getComputedStyle(h).fontWeight)).size`); got != "5 1" {
			u.Errorf("заголовки и их насыщенности: %q", got)
		}
		if u.jsBool(`!![...document.querySelectorAll(".dash-sub .muted")].find((e) => e.textContent.trim() === "waits for")`) {
			u.Errorf("«waits for» без продолжения")
		}
		u.open("/backlog")
		u.click("[data-panel-toggle=bl-filters]")
		if got := u.text(".stat-list:last-child"); !strings.Contains(got, "Pedal rental") {
			u.Errorf("сумма по проектам: %q", got)
		}
	})
}
