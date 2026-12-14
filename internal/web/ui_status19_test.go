//go:build ui

package web

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// экран статуса — счётчики, матрица со ссылкой в поиск, списки, фильтры.
func TestBrowserStatusScreenDOSKA19(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Статус", laneStatuses, nil)
		u.projectWithWorkflow("st", "St", wf)
		epic := u.task("st", "Epic S", map[string]any{"type": "epic"})
		u.task("st", "Child A", map[string]any{"parent": epic.ID, "status": "ready"})
		u.task("st", "Child B", map[string]any{"parent": epic.ID, "status": "ready", "tags": []string{"ios"}, "create_labels": true})
		u.task("st", "Loose", map[string]any{"status": "ready"})
		u.login()
		u.open("/status?project=st")
		u.wait("счётчики", `document.querySelectorAll("[data-status-counters] .st-card").length > 1`)
		if !u.jsBool(`!!document.querySelector('[data-status-counters] [data-k="blocked"]')`) {
			u.Errorf("нет счётчика Blocked")
		}
		if !strings.Contains(u.text("[data-status-matrix]"), "Epic S") {
			u.Errorf("матрица без эпика: %q", u.text("[data-status-matrix]"))
		}
		// Ячейка ведёт в поиск, и поиск находит эти задачи.
		u.nav(func() { u.click("[data-status-matrix] tbody tr:first-child td a") })
		if !strings.Contains(u.jsStr(`location.pathname`), "/search") || u.count("tr.yt-row") != 2 {
			u.Errorf("ячейка матрицы: строк %d", u.count("tr.yt-row"))
		}
		// Фильтр по метке сужает выборку; REST отдаёт те же цифры.
		u.open("/status?project=st&label=ios")
		if !strings.Contains(u.text(".yt-qrow"), "1 issue ") {
			u.Errorf("метка не сузила: %q", u.text(".yt-qrow"))
		}
		var rep service.StatusReportDTO
		u.api("GET", "/api/status?project=st", nil, &rep)
		if rep.Total != 4 || len(rep.Lists) != 5 || len(rep.Matrix.Rows) != 2 {
			u.Errorf("REST: total %d lists %d rows %d", rep.Total, len(rep.Lists), len(rep.Matrix.Rows))
		}
		// Горячая клавиша g t.
		u.open("/")
		u.key("g")
		u.key("t")
		u.wait("переход", `location.pathname === "/status"`)
	})
}
