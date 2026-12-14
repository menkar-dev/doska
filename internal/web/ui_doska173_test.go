//go:build ui

package web

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

const popOpt = `.yt-pop .opt.new[data-create="%s"]`

// «+ New project…» в выборе проекта: общий диалог, затем подтверждение переноса и сама задача в новом проекте.
func TestBrowserNewProjectFromPickerDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		a := u.task("alpha", "Переезжающая", nil)
		u.login()
		u.open("/browse/" + a.Handle())
		u.manualDialogs()
		u.click(`.yt-fields .fr[data-field=project]`)
		u.click(strings.Replace(popOpt, "%s", "project", 1))
		u.wait("диалог проекта", `document.querySelector("#dlg-project").open`)
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-project").open`)
		if u.get(a.ID).Project != "alpha" {
			t.Fatal("Esc перенёс задачу")
		}

		u.click(`.yt-fields .fr[data-field=project]`)
		u.click(strings.Replace(popOpt, "%s", "project", 1))
		u.wait("диалог проекта", `document.querySelector("#dlg-project").open`)
		u.fill("#dlg-project input[name=name]", "Gamma")
		u.click("#dlg-project button.primary")
		u.wait("подтверждение переноса", `document.querySelector("[data-ask]").open`)
		u.click("[data-ask-ok]")
		u.wait("задача в новом проекте", `document.querySelector(".yt-fields .fr[data-field=project] .v").textContent.includes("Gamma")`)
		if p := u.get(a.ID).Project; p != "gamma" {
			t.Fatalf("проект задачи %q", p)
		}
	})
}

// «+ New release…» в выборе релиза: диалог с проектом задачи, созданный релиз встаёт в поле.
func TestBrowserNewReleaseFromPickerDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.project("beta", "Бета")
		b := u.task("beta", "Нужен релиз", nil)
		u.login()
		u.open("/browse/" + b.Handle())
		u.click(`.yt-fields .fr[data-field=fix_version]`)
		u.click(strings.Replace(popOpt, "%s", "release", 1))
		u.wait("диалог релиза", `document.querySelector("#dlg-release").open`)
		if v := u.jsStr(`document.querySelector("#dlg-release select[name=project]").value`); v != "beta" {
			t.Fatalf("проект диалога %q, ждали проект задачи beta", v)
		}
		u.fill("#dlg-release input[name=name]", "2.0")
		u.key("Enter")
		u.wait("релиз в поле", `document.querySelector(".yt-fields .fr[data-field=fix_version] .v").textContent.includes("2.0")`)
		if v := u.get(b.ID).FixVersion; v != "2.0" {
			t.Fatalf("релиз задачи %q", v)
		}
	})
}

// «Add link»: тот же комбобокс, что у спринта; свой списка подсказок больше нет, без выбора связь не уходит.
func urlQ(s string) string { return url.QueryEscape(s) }

func TestBrowserLinkViaComboDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		a := u.task("alpha", "Исходная", nil)
		b := u.task("alpha", "Редкоеслово цель", nil)
		u.login()
		u.open("/browse/" + a.Handle())
		u.click("details.yt-add > summary")
		u.wait("фокус в поиске", `document.activeElement === document.querySelector(".combo input[role=combobox]")`)
		u.fill(".combo input", "Редкоеслово")
		u.wait("подсказка", `!!document.querySelector(".combo li[role=option][data-value]")`)
		if u.jsBool(`!!document.querySelector("ul.link-combo")`) {
			t.Fatal("остался отдельный список подсказок")
		}
		u.key("Enter")
		if v := u.jsStr(`document.querySelector("form[data-form=link] input[name=to]").value`); v != b.Handle() {
			t.Fatalf("ключ в поле %q, ждали %q", v, b.Handle())
		}
		if !u.jsBool(`document.querySelector("[data-link-pick]").textContent.includes("Редкоеслово")`) {
			t.Fatal("выбранная задача не показана на кнопке")
		}
		u.click("form[data-form=link] button:not([type=button])")
		u.waitToast("Link added", false)
	})
}

func TestBrowserLinkNeedsPickDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		a := u.task("alpha", "Одна", nil)
		u.login()
		u.open("/browse/" + a.Handle())
		u.click("details.yt-add > summary")
		u.wait("комбобокс", `!!document.querySelector(".combo")`)
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector(".combo")`)
		u.click("form[data-form=link] button:not([type=button])")
		u.waitToast("Choose an issue", true)
	})
}

// Клавиша n на странице задачи: у обычной задачи — «подзадача» с родителем, у подзадачи — ещё одна в том же родителе.
func TestBrowserNewKeyOnIssuePageDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		a := u.task("alpha", "Родитель", nil)
		u.login()
		u.open("/browse/" + a.Handle())
		u.key("n")
		u.wait("диалог", `document.querySelector("#dlg-issue").open`)
		u.fill("#dlg-issue input[name=title]", "Дочерняя")
		u.key("Enter")
		u.waitToast("Subtask created", false)
		var r struct {
			Tasks []service.TaskDTO `json:"items"`
		}
		u.api("GET", "/api/tasks?parent="+id(a.ID), nil, &r)
		if len(r.Tasks) != 1 || r.Tasks[0].Title != "Дочерняя" {
			t.Fatalf("дочерние: %+v", r.Tasks)
		}

		u.open("/browse/" + r.Tasks[0].Handle())
		u.key("n")
		u.wait("диалог для подзадачи", `document.querySelector("#dlg-issue").open`)
		u.fill("#dlg-issue input[name=title]", "Соседняя")
		u.key("Enter")
		u.waitToast("Subtask created", false)
		u.api("GET", "/api/tasks?parent="+id(a.ID), nil, &r)
		if len(r.Tasks) != 2 {
			t.Fatalf("у родителя %d подзадач, ждали 2", len(r.Tasks))
		}
	})
}

// Клавиша n в поле ввода пишет букву, а не открывает диалог.
func TestBrowserNewKeyTypingOnIssuePageDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		a := u.task("alpha", "Одна", nil)
		u.login()
		u.open("/browse/" + a.Handle())
		u.click("form[data-form=comment] textarea")
		u.key("n")
		u.never("диалог при наборе", `document.querySelector("#dlg-issue").open`, 600*1e6)
	})
}

// «+ New sprint» с поля спринта идёт через ack: DoR в режиме warn спрашивает подтверждение настоящим щелчком.
func TestBrowserNewSprintFromIssueAcksDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "dor", nil, nil)
		a := u.task("dor", "С требованием", nil)
		clSet(u, "dor", clOn("warn", "AC written", "Estimated"), nil)
		u.login()
		u.openIssue(a.ID)
		u.click(`.yt-fields .fr[data-field=sprint]`)
		u.click(`.yt-pop [data-new=sprint]`)
		u.wait("диалог спринта", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "С ack")
		u.key("Enter")
		if txt := u.ackDialog(); !strings.Contains(txt, "AC written") {
			t.Fatalf("в подтверждении нет пункта DoR: %q", txt)
		}
		u.click("#ack-dialog [data-ack-yes]")
		u.wait("задача в спринте", `document.querySelector(".yt-fields .fr[data-field=sprint] .v").textContent.includes("С ack")`)
		if u.get(a.ID).SprintID == nil {
			t.Fatal("задача не в спринте")
		}
	})
}

// У новой задачи нет отмеченных пунктов DoR, поэтому создание сразу в спринт на warn обходится без подтверждения.
func TestBrowserCreateIntoSprintDoRWarnDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "dor", clOn("warn", "AC written", "Estimated"), nil)
		u.sprint("dor", "Спринт", nil)
		u.login()
		u.open("/?project=dor")
		u.click("#main [data-new=issue]:not([data-parent])")
		u.wait("диалог", `document.querySelector("#dlg-issue").open`)
		u.fill("#dlg-issue input[name=title]", "Прямо в спринт")
		u.setValue("#dlg-issue select[name=sprint]", "next")
		u.click("#dlg-issue button.primary")
		u.waitToast("Created", false)
		u.noDialog("создание в спринт")
	})
}

// «Save filter…» с исполнителем agents сохраняет условие, и сохранённый запрос отбирает тех же людей.
func TestBrowserSaveFilterAgentsDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.task("alpha", "У агента", map[string]any{"assignee": "claude-dev"})
		u.task("alpha", "У владельца", map[string]any{"assignee": "owner"})
		u.task("alpha", "Ничья", nil)
		u.login()
		u.open("/?project=alpha&assignee=agents")
		u.click("[data-new=filter]")
		u.wait("диалог", `document.querySelector("#dlg-filter").open`)
		u.fill("#dlg-filter input[name=name]", "Агенты")
		u.key("Enter")
		u.waitToast("Filter saved", false)
		var r struct {
			Filters []struct{ Name, JQL string } `json:"items"`
		}
		u.api("GET", "/api/filters", nil, &r)
		if len(r.Filters) != 1 || !strings.Contains(r.Filters[0].JQL, "assignee is not empty") || !strings.Contains(r.Filters[0].JQL, "assignee != currentUser()") {
			t.Fatalf("фильтры: %+v", r.Filters)
		}
		var found struct {
			Tasks []service.TaskDTO `json:"items"`
		}
		u.api("GET", "/api/tasks?jql="+urlQ(r.Filters[0].JQL), nil, &found)
		if len(found.Tasks) != 1 || found.Tasks[0].Title != "У агента" {
			t.Fatalf("запрос отобрал %+v", found.Tasks)
		}
	})
}

// Имя нового спринта считается при открытии диалога, а не берётся из страницы: спринт, заведённый после загрузки, учтён.
func TestBrowserSprintNameFreshDOSKA173(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/sprints?project=alpha")
		if u.jsBool(`document.querySelector("#dlg-sprint").hasAttribute("data-next")`) {
			t.Fatal("имя спринта снова считается на сервере при каждом показе страницы")
		}
		// Закрытые спринты тоже занимают имена: сервер считает по всем.
		for _, n := range []string{"Sprint 1", "Sprint 2"} {
			sp := u.sprint("alpha", n, nil)
			u.startSprint(sp.ID)
			u.api("POST", fmt.Sprintf("/api/sprints/%d/complete", sp.ID), map[string]any{"move_to": "backlog"}, nil)
		}
		u.click("[data-new=sprint]")
		u.wait("диалог", `document.querySelector("#dlg-sprint").open`)
		if v := u.jsStr(`document.querySelector("#dlg-sprint input[name=name]").value`); v != "Sprint 3" {
			t.Fatalf("имя по умолчанию %q, ждали Sprint 3", v)
		}
	})
}
