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
