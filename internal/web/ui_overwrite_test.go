//go:build ui

package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Открытая правка сохраняется относительно значения, которое человек видел: чужую правку того же поля она не
// затирает молча, чужая правка другого поля и свои записи ей не мешают.
func TestBrowserOpenEditNeverOverwritesDOSKA268(t *testing.T) {
	const title, desc = `[data-inline-input=title]`, `textarea[data-inline-input=description]`
	start := func(u *U) int64 {
		clProject(u, "ow", nil, nil)
		tk := u.task("ow", "Прежний заголовок", map[string]any{"description": "Прежнее описание"})
		clSet(u, "ow", nil, clOn("none", "Первый пункт", "Второй пункт"))
		u.login()
		u.slowRefresh()
		u.openIssue(tk.ID)
		u.js(`document.querySelector("[data-checklist=cf_dod]").open = true`, nil)
		return tk.ID
	}
	has := func(sel string) string { return "!!document.querySelector(" + jsq(sel) + ")" }
	value := func(sel, v string) string {
		return "(document.querySelector(" + jsq(sel) + ") || {}).value === " + jsq(v)
	}
	openTitle := func(u *U) {
		u.clickUntil("h1.yt-summary", "заголовок в правке", has(title))
		u.setValue(title, "Мой заголовок")
	}
	comment := func(u *U) {
		u.fill("form[data-form=comment] textarea", "Свой комментарий")
		u.click("form[data-form=comment] button:not([type=button])")
		u.waitToast("Comment added", false)
		u.wait("комментарий на странице", `[...document.querySelectorAll(".entry-text")].some((e) => e.textContent.includes("Свой комментарий"))`)
	}
	tick := func(u *U) {
		u.click(`[data-checklist=cf_dod] input[data-cl-item=i2]`)
		u.wait("галочка сохранена", has(`li.done[data-cl-id=i2]`))
	}
	enter := func(u *U, sel string) {
		u.js(`document.querySelector(`+jsq(sel)+`).focus()`, nil)
		u.key("Enter")
	}
	other := func(m map[string]any) map[string]any { m["author"] = "claude-a"; return m }
	clEdit := func(id, text string) map[string]any {
		return other(map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"edit": []any{map[string]any{"id": id, "text": text}}}}})
	}
	note := func(form string, parts ...string) string {
		js := "((t) => t"
		for _, p := range parts {
			js += " && t.includes(" + jsq(p) + ")"
		}
		return js + ")((document.querySelector(" + jsq(form+" > .conflict") + ") || {}).textContent)"
	}
	// slowPatch придерживает ответы PATCH, пока тест не вызовет __go(): запись уже на сервере, страница о ней не знает.
	slowPatch := func(u *U) {
		u.js(`(() => { const f = window.fetch.bind(window); let go; const gate = new Promise((ok) => { go = ok; }); window.__sent = 0;
  window.__go = () => { window.fetch = f; go(); };
  window.fetch = async (url, o) => { const r = await f(url, o); if (o && o.method === "PATCH") { window.__sent++; await gate; } return r; }; })()`, nil)
	}
	item := func(u *U, tk int64) string { return u.get(tk).Fields["cf_dod"].Items[0].Text }

	for _, own := range []struct {
		name string
		do   func(*U)
	}{{"комментарий", comment}, {"галочка", tick}} {
		t.Run("заголовок и свой "+own.name, func(t *testing.T) {
			uiTest(t, func(u *U) {
				tk := start(u)
				openTitle(u)
				u.patch(tk, other(map[string]any{"title": "Чужой заголовок"}))
				own.do(u)
				enter(u, title)
				u.waitToast("Not saved", true)
				u.wait("набранное и предупреждение", value(title, "Мой заголовок")+" && "+has(".yt-editing .conflict"))
				if got := u.get(tk).Title; got != "Чужой заголовок" {
					u.Fatalf("чужой заголовок затёрт: %q", got)
				}
				own.do(u) // своя запись и после отказа не делает перезапись молчаливой
				u.patch(tk, other(map[string]any{"title": "Ещё один чужой"}))
				enter(u, title)
				u.waitToast("Not saved", true)
				u.wait("поле снова готово", `!document.querySelector("[data-inline-save=title]").disabled`)
				enter(u, title)
				u.waitToast("Summary saved", false)
				if got := u.get(tk).Title; got != "Мой заголовок" {
					u.Fatalf("осознанная перезапись не прошла: %q", got)
				}
			})
		})
	}
	t.Run("описание и своя галочка", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := start(u)
			u.clickUntil(".yt-desc", "описание в правке", has(desc))
			u.setValue(desc, "Моё описание")
			u.patch(tk, other(map[string]any{"description": "Чужое описание"}))
			tick(u)
			u.click("[data-inline-save=description]")
			u.waitToast("Not saved", true)
			u.wait("набранное на месте", value(desc, "Моё описание"))
			if got := u.get(tk).Description; got != "Чужое описание" {
				u.Fatalf("чужое описание затёрто: %q", got)
			}
		})
	})
	// Другое поле и свои записи всех видов отказа не дают.
	t.Run("без ложного отказа", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := start(u)
			openTitle(u)
			comment(u)
			tick(u)
			u.click(".fr[data-field=spent]")
			u.fill(".fr[data-field=spent] .yt-pop input[name=time]", "1h")
			u.click(".fr[data-field=spent] .yt-pop form button")
			u.waitToast("Time logged", false)
			u.js(`window.__up = false; TBIssue.upload(new File(["x"], "a.txt", { type: "text/plain" }), "a.txt").then(() => { window.__up = true; })`, nil)
			u.wait("вложение", "window.__up")
			u.patch(tk, other(map[string]any{"priority": "P0", "description": "Чужое описание"}))
			enter(u, title)
			u.waitToast("Summary saved", false)
			if got := u.get(tk); got.Title != "Мой заголовок" || got.PriorityLabel != "P0" || got.Description != "Чужое описание" {
				u.Fatalf("после сохранения: %q %s %q", got.Title, got.PriorityLabel, got.Description)
			}
		})
	})
	t.Run("поле панели", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := start(u)
			due := ".fr[data-field=due] .yt-pop input"
			open := func(v string) {
				u.clickUntil(".fr[data-field=due]", "срок открыт", has(due))
				u.setValue(due, v)
			}
			open("2027-01-15")
			u.patch(tk, other(map[string]any{"priority": "P0"}))
			enter(u, due)
			u.waitToast("Due date: 2027-01-15", false)
			u.wait("срок на странице", `document.querySelector(".fr[data-field=due]").dataset.current === "2027-01-15"`)
			open("2027-02-20")
			u.patch(tk, other(map[string]any{"due": "2027-03-30"}))
			u.js(`void TB.refresh()`, nil)
			u.wait("приоритет перечитан вокруг", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P0"`)
			enter(u, due)
			u.waitToast("Not saved", true)
			if got := u.get(tk).Due; got != "2027-03-30" {
				u.Fatalf("чужой срок затёрт: %q", got)
			}
		})
	})
	t.Run("пункт чеклиста", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := start(u)
			in := `li[data-cl-id=i1] .cl-edit-in`
			open := func(v string) {
				u.js(`document.querySelector('li[data-cl-id=i1] [data-cl-act=edit]').click()`, nil)
				u.wait("пункт в правке", has(in))
				u.setValue(in, v)
			}
			open("Мой пункт")
			u.patch(tk, clEdit("i1", "Чужой пункт"))
			enter(u, in)
			u.waitToast("Not saved", true)
			u.wait("набранное и чужой текст", value(in, "Мой пункт")+` && document.querySelector("li[data-cl-id=i1] .conflict").textContent.includes("Чужой пункт")`)
			if got := item(u, tk); got != "Чужой пункт" {
				u.Fatalf("чужой пункт затёрт: %q", got)
			}
			// Уход из поля — не согласие перезаписать, а своя запись набранное не стирает.
			comment(u)
			u.wait("набранное пережило перечитывание", value(in, "Мой пункт"))
			if got := item(u, tk); got != "Чужой пункт" {
				u.Fatalf("затёрт уходом из поля: %q", got)
			}
			enter(u, in)
			u.wait("записано осознанно", `!document.querySelector(".cl-edit-in") && document.querySelector("li[data-cl-id=i1] .cl-text").textContent === "Мой пункт"`)
			// Чужая правка соседнего пункта и поля не мешает.
			open("Мой второй")
			u.patch(tk, clEdit("i2", "Чужой сосед"))
			u.patch(tk, other(map[string]any{"priority": "P0"}))
			enter(u, in)
			u.wait("оба текста на месте", `document.querySelector("li[data-cl-id=i1] .cl-text")?.textContent === "Мой второй" && document.querySelector("li[data-cl-id=i2] .cl-text").textContent === "Чужой сосед"`)
		})
	})
	t.Run("удалённый пункт", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := start(u)
			u.js(`document.querySelector('li[data-cl-id=i1] [data-cl-act=edit]').click()`, nil)
			in := `li[data-cl-id=i1] .cl-edit-in`
			u.setValue(in, "Мой пункт")
			u.patch(tk, other(map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"remove": []string{"i1", "i2"}}}}))
			enter(u, in)
			u.waitToast("Not saved", true)
			u.wait("сказано, что пункт удалён", note("li[data-cl-id=i1]", "removed", "new item"))
			comment(u) // перечитывание: пункта на сервере нет, набранное остаётся
			u.wait("набранное на месте", value(in, "Мой пункт")+" && "+note("li[data-cl-id=i1]", "removed"))
			enter(u, in)
			u.wait("добавлен новым пунктом", `!document.querySelector(".cl-edit-in") && document.querySelector(".cl-text")?.textContent === "Мой пункт"`)
			if got := u.get(tk).Fields["cf_dod"].Items; len(got) != 1 || !got[0].Required {
				u.Fatalf("пункты: %+v", got)
			}
		})
	})
	t.Run("страницу перечитали, пока шёл отказ", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := start(u)
			in := `li[data-cl-id=i1] .cl-edit-in`
			u.js(`document.querySelector('li[data-cl-id=i1] [data-cl-act=edit]').click()`, nil)
			u.setValue(in, "Мой пункт")
			u.patch(tk, clEdit("i1", "Чужой пункт"))
			slowPatch(u)
			enter(u, in)
			u.wait("отказ в пути", "window.__sent > 0")
			u.js(`window.__r = false; TB.refresh().then(() => { window.__r = true; })`, nil)
			u.wait("страница перечитана", `window.__r && !document.querySelector(".cl-edit-in")`)
			u.js(`window.__go()`, nil)
			u.wait("поле и предупреждение вернулись", value(in, "Мой пункт")+" && "+note("li[data-cl-id=i1]", "Чужой пункт"))
			u.js(`document.querySelector('li[data-cl-id=i1] [data-cl-act=edit]').click()`, nil)
			if n := u.count(".cl-edit-in"); n != 1 {
				u.Fatalf("полей правки: %d", n)
			}
		})
	})
	t.Run("своя же правка в пути", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := start(u)
			pick := func(p string) {
				u.clickUntil(".fr[data-field=priority]", "выбор приоритета", has(".fr[data-field=priority] .yt-pop"))
				u.clickJS(`.fr[data-field=priority] .yt-pop .opt[data-value=` + p + `]`)
			}
			slowPatch(u)
			pick("P0")
			u.wait("первая записана", "window.__sent === 1")
			pick("P1")
			u.wait("вторая отправлена", "window.__sent === 2")
			u.js(`window.__go()`, nil)
			u.wait("вторая записана", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P1"`)
			if got := u.get(tk).PriorityLabel; got != "P1" || u.jsBool(`window.__toasts.some((x) => x.bad)`) {
				u.Fatalf("приоритет %s, тосты: %s", got, u.jsStr(`JSON.stringify(window.__toasts)`))
			}
		})
	})
	t.Run("спринт", func(t *testing.T) {
		uiTest(t, func(u *U) {
			sp := u.sprint("", "Прежний", map[string]any{"end_date": "2027-01-10"})
			u.login()
			u.open("/sprints")
			name := `form[data-sprint-edit="` + id(sp.ID) + `"] input[name=name]`
			save := `form[data-sprint-edit="` + id(sp.ID) + `"] button:not([type=button])`
			edit := func(m map[string]any) { u.api("PATCH", "/api/v1/sprints/"+id(sp.ID), other(m), nil) }
			u.click(`button[data-sprint-edit-open="` + id(sp.ID) + `"]`)
			u.setValue(name, "Мой спринт")
			edit(map[string]any{"name": "Чужой спринт", "end_date": "2027-02-20"})
			u.js(`void TB.refresh()`, nil)
			u.wait("страница перечитана вокруг правки", `document.querySelector("h2").parentElement.textContent.includes("Чужой спринт") || document.body.textContent.includes("Чужой спринт")`)
			u.click(save)
			u.waitToast("while you were editing", true)
			u.wait("набранное на месте", value(name, "Мой спринт")+` && !document.querySelector("[data-seen]")`)
			sform := `form[data-sprint-edit="` + id(sp.ID) + `"]`
			u.wait("поле, чужое значение и что делать", note(sform, "Sprint name", "Чужой спринт", "save again", "Cancel"))
			u.js(`void TB.refresh()`, nil)
			u.never("предупреждение пропало", "!"+note(sform, "Чужой спринт"), 500*time.Millisecond)
			if got := u.getSprint(sp.ID); got.Name != "Чужой спринт" {
				u.Fatalf("чужое имя затёрто: %q", got.Name)
			}
			u.click(save)
			u.waitToast("Sprint", false)
			if got := u.getSprint(sp.ID); got.Name != "Мой спринт" || got.EndDate != "2027-02-20" {
				u.Fatalf("после перезаписи: %q, конец %q", got.Name, got.EndDate)
			}
			// «Отмена» после отказа отбрасывает набранное: повторное открытие показывает чужое.
			long := "<b>" + strings.Repeat("я", 50) + "</b>"
			pen := `button[data-sprint-edit-open="` + id(sp.ID) + `"]`
			u.wait("форма закрыта", `!document.querySelector("details.rel-edit[open]") && document.querySelector(`+jsq(name)+`).value === "Мой спринт"`)
			u.click(pen)
			u.setValue(name, "Ненужное")
			edit(map[string]any{"name": long})
			u.click(save)
			u.wait("чужое текстом, не разметкой", note(sform, long)+` && !document.querySelector(".conflict b")`)
			u.click(sform + " [data-sprint-edit-cancel]")
			u.click(pen)
			u.wait("в форме чужое", value(name, long)+` && !document.querySelector(".conflict, [data-seen]")`)
		})
	})
	t.Run("релиз", func(t *testing.T) {
		uiTest(t, func(u *U) {
			u.project("rel", "Релизы")
			var v service.VersionDTO
			u.api("POST", "/api/projects/rel/versions", map[string]any{"name": "1.0", "description": "Прежнее"}, &v)
			get := func() service.VersionDTO {
				var out struct{ Version service.VersionDTO }
				u.api("GET", "/api/v1/versions/"+id(v.ID), nil, &out)
				return out.Version
			}
			u.login()
			u.open("/releases?project=rel")
			form := `form[data-version-edit="` + id(v.ID) + `"]`
			u.js(`document.querySelector(`+jsq(form)+`).closest("details").open = true`, nil)
			u.setValue(form+" input[name=description]", "Моё")
			u.api("PATCH", "/api/v1/versions/"+id(v.ID), other(map[string]any{"description": "Чужое", "release_date": "2027-02-20"}), nil)
			u.click(form + " button:not([type=button])")
			u.waitToast("while you were editing", true)
			u.wait("набранное на месте", value(form+" input[name=description]", "Моё")+` && document.querySelector(`+jsq(form)+`).elements.release_date.value === "2027-02-20"`)
			if got := get(); got.Description != "Чужое" {
				u.Fatalf("чужое описание затёрто: %+v", got)
			}
			u.wait("поле и чужое значение", note(form, "Version description", "Чужое"))
			u.click(form + " button:not([type=button])")
			u.waitToast("Release", false)
			if got := get(); got.Description != "Моё" || got.ReleaseDate != "2027-02-20" {
				u.Fatalf("после перезаписи: %+v", got)
			}
			u.wait("записанное на странице", `document.querySelector(`+jsq(form)+`).elements.description.defaultValue === "Моё"`)
			u.setValue(form+" input[name=description]", "Ненужное")
			u.click(form + " [data-version-edit-cancel]")
			u.wait("форма закрыта, набранное отброшено", `!document.querySelector("details.rel-edit[open]") && `+value(form+" input[name=description]", "Моё"))
		})
	})
	t.Run("комментарий", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := start(u)
			comment(u)
			var entry int64
			if err := u.st.DB.QueryRow(`SELECT id FROM entries WHERE task_id = ? AND kind = 'comment'`, tk).Scan(&entry); err != nil {
				u.Fatalf("номер комментария: %v", err)
			}
			form := `form[data-form=comment-edit][data-entry="` + id(entry) + `"]`
			u.click(`button[data-comment-edit="` + id(entry) + `"]`)
			u.setValue(form+" textarea", "Мой новый текст")
			if _, err := u.st.EditComment(context.Background(), entry, store.Owner(), "Текст из другого окна", true); err != nil {
				u.Fatalf("правка из другого окна: %v", err)
			}
			tick(u)
			u.wait("правка пережила перечитывание", value(form+" textarea", "Мой новый текст")+` && !document.querySelector(`+jsq(form)+`).hidden`)
			u.click(form + " button:not([type=button])")
			u.waitToast("while you were editing", true)
			u.wait("набранное на месте", value(form+" textarea", "Мой новый текст")+` && !document.querySelector("[data-seen]")`)
			u.wait("чужой текст виден", note(form, "Comment text", "Текст из другого окна")+` && !document.querySelector(`+jsq(form)+`).closest("li.entry").querySelector(".entry-text").hidden`)
			if got := u.comments(tk); !strings.Contains(strings.Join(got, "|"), "Текст из другого окна") {
				u.Fatalf("чужой текст затёрт: %q", got)
			}
			u.click(form + " button:not([type=button])")
			u.waitToast("Comment", false)
			u.wait("записано осознанно", `[...document.querySelectorAll(".entry-text")].some((e) => e.textContent.includes("Мой новый текст"))`)
		})
	})
}
