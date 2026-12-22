//go:build ui

package web

import (
	"fmt"
	"net/url"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// каждый фильтр из «More filters» действительно сужает доску —
// меняет параметр адреса и набор карточек.
func TestBrowserBoardMoreFiltersNarrowDOSKA62(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("fl", "Filters")
		var v struct{ ID int64 }
		u.api("POST", "/api/projects/fl/versions", map[string]any{"name": "1.0"}, &v)
		plain := u.task("fl", "Plain", map[string]any{"status": "in_progress"})
		bug := u.task("fl", "Buggy", map[string]any{"status": "in_progress", "type": "bug"})
		rel := u.task("fl", "Released", map[string]any{"status": "in_progress", "fix_version": "1.0"})
		tag := u.task("fl", "Tagged", map[string]any{"status": "in_progress", "tags": []string{"ux"}, "create_labels": true})
		mine := u.task("fl", "Mine", map[string]any{"status": "in_progress", "assignee": store.Owner()})
		u.login()
		u.viewport(1440, 900)
		all := []*service.TaskDTO{plain, bug, rel, tag, mine}
		cases := []struct {
			sel, val, param, want string
			only                  *service.TaskDTO
		}{
			{`select[aria-label="Type"]`, "bug", "type", "bug", bug},
			{`select[aria-label="Release"]`, fmt.Sprint(v.ID), "fix_version", fmt.Sprint(v.ID), rel},
			{`select[aria-label="Label"]`, "ux", "tag", "ux", tag},
			{`select[aria-label="Assignee"]`, "mine", "assignee", "mine", mine},
		}
		for _, c := range cases {
			u.open("/?project=fl&sprint=")
			u.wait("доска", `document.querySelectorAll(".board article.card").length === 5`)
			u.click(`details.yt-filters > summary`)
			u.nav(func() { u.setValue(c.sel, c.val) })
			u.wait("карточки сужены", fmt.Sprintf(`document.querySelectorAll(".board article.card").length === 1 && !!document.querySelector(%s)`, jsq(cardSel(c.only.ID))))
			if got := url.Values(mustQuery(u.url()))[c.param]; len(got) != 1 || got[0] != c.want {
				u.Errorf("%s: в адресе %s=%v, ждали %q (%s)", c.sel, c.param, got, c.want, u.url())
			}
			_ = all
		}
		// Сортировка: параметр доходит до адреса и сохраняется, карточки остаются.
		u.open("/?project=fl&sprint=")
		u.wait("доска", `document.querySelectorAll(".board article.card").length === 5`)
		u.click(`details.yt-filters > summary`)
		u.nav(func() { u.setValue(`select[aria-label="Sort"]`, "updated") })
		u.wait("после сортировки", `document.querySelectorAll(".board article.card").length === 5`)
		if got := mustQuery(u.url())["sort"]; len(got) != 1 || got[0] != "updated" {
			u.Errorf("sort в адресе: %v (%s)", got, u.url())
		}
		if u.jsStr(`new URLSearchParams(location.search).has("\u0001") ? "bad" : "ok"`) != "ok" {
			u.Errorf("в адресе параметр с управляющим байтом")
		}
	})
}

func mustQuery(raw string) url.Values {
	p, err := url.Parse(raw)
	if err != nil {
		return url.Values{}
	}
	return p.Query()
}
