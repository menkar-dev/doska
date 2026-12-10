//go:build ui

package main

import (
	"fmt"
	"strings"
	"testing"
)

// статуса Blocked нет, блокировку показывает красный маркер
// «Blocked by KEY Title» — на карточке доски, в бэклоге, в поиске, в
// планировании и на странице задачи; несколько блокеров — первый и «+N»;
// закрытый блокер маркер гасит, переоткрытый возвращает; статус не меняется.
func TestBrowserBlockedMarkerDOSKA60(t *testing.T) {
	uiTest(t, func(u *U) {
		legacyStandardWorkflow(t, u.st) // колонка общей доски берёт цвет у первого процесса с таким ключом
		u.project("mk", "Marker")
		sp := u.sprint("", "Sprint M", nil)
		u.startSprint(sp.ID)
		b1 := u.task("mk", "First blocker title", nil)
		b2 := u.task("mk", "Second blocker", nil)
		held := u.task("mk", "Held card", map[string]any{"sprint": id(sp.ID), "blocked_by": []int64{b1.ID, b2.ID}})
		single := u.task("mk", "Single held", map[string]any{"sprint": id(sp.ID), "blocked_by": []int64{b2.ID}})
		free := u.task("mk", "Free card", map[string]any{"sprint": id(sp.ID)})
		u.login()
		u.viewport(1440, 900)
		u.open("/?project=mk")
		sel := cardSel(held.ID) + " .blockers"
		u.wait("маркер на карточке", `!!document.querySelector(`+jsq(sel+" a.blk")+`)`)
		want := fmt.Sprintf("Blocked by %s First blocker title", b1.Handle())
		if got := u.text(sel + " a.blk"); got != want {
			u.Errorf("маркер: %q, ждали %q", got, want)
		}
		if href := u.jsStr(`document.querySelector(` + jsq(sel+" a.blk") + `).getAttribute("href")`); href != "/browse/"+b1.Handle() {
			u.Errorf("ссылка маркера %q", href)
		}
		if got := u.text(sel + " .blk-more"); got != "+1" {
			u.Errorf("«+N»: %q", got)
		}
		if u.count(cardSel(single.ID)+" .blk-more") != 0 || u.count(cardSel(free.ID)+" .blockers") != 0 {
			u.Errorf("лишний «+N» у одиночной или маркер у свободной карточки")
		}
		// Цвет — красный токена --bad, плашка не шире карточки.
		var m struct {
			Color, Bg string
			Fits      bool
		}
		u.js(`(() => { const a = document.querySelector(`+jsq(sel+" a.blk")+`), c = a.closest(".card").getBoundingClientRect(), r = a.getBoundingClientRect();
  const s = getComputedStyle(a); return {Color: s.color, Bg: s.backgroundColor, Fits: r.right <= c.right + 1}; })()`, &m)
		if m.Color == "" || m.Bg == "rgba(0, 0, 0, 0)" || !m.Fits {
			u.Errorf("вид маркера: %+v", m)
		}
		// Фильтр Blocked на доске.
		u.open("/?project=mk&blocked=1")
		u.wait("фильтр Blocked", `!!document.querySelector(`+jsq(cardSel(held.ID))+`)`)
		if u.count(cardSel(free.ID)) != 0 || u.count(cardSel(single.ID)) != 1 {
			u.Errorf("фильтр Blocked на доске: свободная %d, заблокированная %d", u.count(cardSel(free.ID)), u.count(cardSel(single.ID)))
		}
		// Бэклог — без задач открытого спринта: заблокированные из спринта в него не попадают;
		// вне спринта задача с блокером видна с маркером, а сами блокеры (без маркера) отфильтрованы.
		u.task("mk", "Loose held", map[string]any{"blocked_by": []int64{b1.ID}})
		u.open("/backlog?project=mk&blocked=1&sprint=")
		u.wait("бэклог", `document.querySelector(".backlog") !== null`)
		if n := u.count(".backlog .row"); n != 1 || u.count(".backlog .row .blockers a.blk") != 1 {
			u.Errorf("бэклог с фильтром Blocked: строк %d", n)
		}
		// Поиск и JQL is: blocked.
		u.open("/search?jql=" + "is%3A+blocked")
		u.wait("результаты поиска", `document.querySelector(".search-results") !== null`)
		if n := u.count(".search-results tr.yt-row .blockers a.blk"); n != 3 { // held, single и loose
			u.Errorf("поиск is: blocked: маркеров %d", n)
		}
		// Планирование.
		u.open("/sprints/plan?sprint=" + id(sp.ID))
		u.wait("планирование", `document.querySelector("[data-plan]") !== null`)
		if n := u.count(`.sp-list[data-plan-list="sprint"] .sp-row .t a.blk`); n != 2 {
			u.Errorf("планирование: маркеров в спринте %d", n)
		}
		// Страница задачи.
		u.open("/browse/" + held.Handle())
		u.wait("страница задачи", `!!document.querySelector(".yt-ihead .blockers a.blk")`)
		if got := u.text(".yt-ihead .blockers a.blk"); got != want {
			u.Errorf("маркер на странице: %q", got)
		}
		// Блокеры закрыты — маркер гаснет сам при автообновлении, статус тот же.
		before := u.get(single.ID).Status
		u.open("/?project=mk")
		u.wait("доска", `!!document.querySelector(`+jsq(sel)+`)`)
		u.patch(b2.ID, map[string]any{"status": "done"})
		u.refreshMark()
		u.waitRefreshed("доска после закрытия блокера")
		u.wait("маркер single погас", `document.querySelector(`+jsq(cardSel(single.ID))+`) && !document.querySelector(`+jsq(cardSel(single.ID)+" .blockers")+`)`)
		if !strings.HasPrefix(u.text(sel+" a.blk"), "Blocked by "+b1.Handle()) || u.count(sel+" .blk-more") != 0 {
			u.Errorf("у held остался только первый блокер: %q", u.text(sel))
		}
		if after := u.get(single.ID).Status; after != before {
			u.Errorf("статус сменился сам: %s → %s", before, after)
		}
	})
}
