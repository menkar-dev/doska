//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// DOSKA-215: свёрнутая группа не должна разворачиваться при автообновлении.
// refresh() подменяет main.innerHTML, а groups.js применяет сохранённую свёртку
// один раз при загрузке страницы — новая разметка приходит развёрнутой.
// Снимки до/после — при QA_SHOTS=каталог.
func TestBrowserCollapsedGroupSurvivesRefreshDOSKA215(t *testing.T) {
	uiTest(t, func(u *U) {
		e1, _, kids := u.epicFixture()
		sp := u.sprint("grp", "Спринт", nil)
		for _, tk := range kids {
			u.patch(tk.ID, map[string]any{"sprint": sp.Name})
		}
		u.login()
		shot := func(name string) {
			if d := os.Getenv("QA_SHOTS"); d != "" {
				os.MkdirAll(d, 0o755)
				u.shot(filepath.Join(d, name+".png"), 1200)
			}
		}
		for _, c := range []struct{ name, path, group string }{
			{"sprint", "/sprints?project=grp&group=epic", `section.grp[data-group="s` + fmt.Sprint(sp.ID) + `:e` + fmt.Sprint(e1.ID) + `"]`},
			{"backlog", "/backlog?group=epic", `section.grp[data-group]`}, // дети в спринте: в бэклоге остались только эпики
		} {
			u.open(c.path)
			u.click(c.group + " .grp-toggle")
			u.wait(c.name+": группа свёрнута", `document.querySelector('`+c.group+`').classList.contains("collapsed")`)
			shot("215-" + c.name + "-before")
			u.refreshMark()
			u.waitRefreshed(c.name)
			shot("215-" + c.name + "-after")
			if !u.jsBool(`document.querySelector('` + c.group + `').classList.contains("collapsed")`) {
				u.Errorf("%s: после автообновления свёрнутая группа развернулась (localStorage хранит свёртку: %v)", c.name,
					u.jsBool(`(localStorage.getItem("tb.groups.`+map[string]string{"sprint": "sprints", "backlog": "backlog"}[c.name]+`")||"").length > 2`))
			}
		}
	})
}
