//go:build ui

package web

import (
	"fmt"
	"testing"
)

func TestBrowserDisplayNames(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		mia, leo := u.person("mia"), u.person("leo")
		u.login()
		u.role("alpha", mia.ID, "developer")
		u.role("alpha", leo.ID, "developer")
		mine := u.task("alpha", "Mia holds this", map[string]any{"assignee": "mia"})
		waits := u.task("alpha", "Leo waits", map[string]any{"assignee": "leo"})
		u.api("POST", "/api/v1/issues/"+id(mine.ID)+"/links", map[string]any{"type": "blocks", "to": id(waits.ID)}, nil)
		for uid, name := range map[int64]string{mia.ID: "Mia Stone", leo.ID: "Leo Park"} {
			if got := u.send("PATCH", "/api/v1/users/"+id(uid), fmt.Sprintf(`{"name":%q}`, name)); got != "200" {
				u.Fatalf("переименование: %s", got)
			}
		}

		shows := func(path, sel, text string) {
			u.open(path)
			u.wait(path+": "+text, fmt.Sprintf(`[...document.querySelectorAll(%q)].some(e => e.textContent.includes(%q))`, sel, text))
		}
		sp := u.sprint("", "Now", nil)
		u.patch(mine.ID, map[string]any{"sprint": id(sp.ID)})
		u.startSprint(sp.ID)
		shows("/?project=alpha", "body", "Mia holds this")
		if n := u.count(`.yt-ava[title^="Mia Stone (mia)"]`); n == 0 {
			u.Errorf("доска: у аватара нет имени и подписи")
		}
		shows("/backlog?project=alpha&assignee=leo", "#main li.row .who", "Leo Park")
		shows("/search?jql=assignee%20%3D%20mia", "#main td.c-assignee", "Mia Stone")
		shows(fmt.Sprintf("/browse/%s", mine.Key), ".yt-fields [data-field=assignee] .v", "Mia Stone")

		u.click(`.fr[data-field=assignee]`)
		visible := `[...document.querySelectorAll(".fr[data-field=assignee] .yt-pop .opt:not(.free)")].filter(o => !o.hidden).map(o => o.dataset.value).join()`
		for _, typed := range []string{"leo", "Park"} {
			u.fill(`.fr[data-field=assignee] .yt-pop .q`, typed)
			u.wait("поиск "+typed, visible+` === "leo"`)
		}
		u.click(`.fr[data-field=assignee] .yt-pop .opt[data-value=leo]`)
		u.wait("назначен", `document.querySelector(".yt-fields [data-field=assignee]").dataset.current === "leo"`)
		u.wait("история", `[...document.querySelectorAll(".yt-changes li")].some(li => li.textContent.includes("Mia Stone") && li.textContent.includes("Leo Park"))`)
		u.patch(mine.ID, map[string]any{"assignee": "mia"})

		u.open("/backlog?project=alpha")
		u.newForm("#main [data-new=issue]:not([data-parent])")
		u.fill("#dlg-issue input[name=assignee]", "Leo Park")
		if got := u.submitNew("By display name").Assignee; got != "leo" {
			u.Errorf("исполнитель по имени: %q", got)
		}

		u.logout()
		u.loginUser("mia", "mia-password-1")
		shows("/dashboard", ".dash", "Mia holds this")
		shows("/dashboard", ".dash", "Leo waits")
		shows("/search?jql=assignee%20%3D%20currentUser()", "#main", "Mia holds this")
		shows("/dashboard", "header.top a.who", "Mia Stone")
	})
}

func TestBrowserRenameAgent(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.login()
		u.open("/settings/users")
		u.click(`[data-new=agent]`)
		u.fill(`#dlg-agent input[name=name]`, "bot-docs")
		u.fill(`#dlg-agent input[name=display_name]`, "Docs Helper")
		u.click(`#dlg-agent button.primary`)
		row := `tr[data-sig="bot-docs"]`
		shown := `document.querySelector('` + row + ` [data-shown]')?.textContent`
		u.wait("created with a display name", shown+` === "Docs Helper"`)
		bot := u.task("alpha", "Bot holds this", map[string]any{"assignee": "bot-docs"})

		u.click(row + ` [data-act=rename]`)
		u.wait("the dialog holds the present name", `document.querySelector("#dlg-name input[name=name]").value === "Docs Helper"`)
		u.fill(`#dlg-name input[name=name]`, "Night Writer")
		u.click(`#dlg-name button.primary`)
		u.wait("renamed", shown+` === "Night Writer"`)
		if got := u.jsStr(`document.querySelector('` + row + ` code').textContent`); got != "bot-docs" {
			u.Errorf("signature: %q", got)
		}

		sp := u.sprint("", "Now", nil)
		u.patch(bot.ID, map[string]any{"sprint": id(sp.ID)})
		u.startSprint(sp.ID)
		u.open("/?project=alpha")
		u.wait("the board", `document.querySelector('.yt-ava[title^="Night Writer (bot-docs)"]') !== null`)
		u.open("/browse/" + bot.Key)
		u.wait("the issue", `document.querySelector(".yt-fields [data-field=assignee] .v").textContent.includes("Night Writer")`)
		u.wait("data keeps the signature", `document.querySelector(".yt-fields [data-field=assignee]").dataset.current === "bot-docs"`)
	})
}
