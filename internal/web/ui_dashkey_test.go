//go:build ui

package web

import (
	"fmt"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// Длинный ключ (PRILAVOK-11, префикс до 10 букв) не наезжает на заголовок в списках экрана статуса и дашборда:
// колонка ключа — по самому длинному ключу списка, а не фиксированные 74px.
func TestBrowserDashKeyDoesNotOverlapTitle(t *testing.T) {
	uiTest(t, func(u *U) {
		u.api("POST", "/api/projects", map[string]any{"key": "longprefix", "name": "Long prefix", "prefix": "PRILAVOKXY"}, nil)
		var first *service.TaskDTO
		for i := 0; i < 11; i++ {
			tk := u.task("longprefix", fmt.Sprintf("Task %d with a title long enough to wrap onto a second line", i), nil)
			if first == nil {
				first = tk
			} else {
				u.api("POST", fmt.Sprintf("/api/tasks/%d/links", tk.ID), map[string]any{"type": "blocked_by", "to": first.ID, "author": "ui-test"}, nil)
			}
		}
		u.login()
		const overlap = `(() => {
		  const rows = [...document.querySelectorAll(".dash-row")].filter(r => r.querySelector(".dash-key") && r.querySelector(".dash-title"));
		  const bad = rows.filter(r => {
		    // По содержимому, а не по рамке span: рамка держит ширину колонки, текст вылезает за неё.
		    const rg = document.createRange(); rg.selectNodeContents(r.querySelector(".dash-key"));
		    const k = rg.getBoundingClientRect(), t = r.querySelector(".dash-title").getBoundingClientRect();
		    return k.right > t.left + 0.5;
		  }).map(r => r.querySelector(".dash-key").textContent.trim());
		  return {rows: rows.length, bad};
		})()`
		for _, w := range []int{1232, 700} {
			u.viewport(w, 900)
			u.open("/status?project=longprefix")
			u.wait("списки", `document.querySelectorAll(".dash-row .dash-key").length > 0`)
			var res struct {
				Rows int      `json:"rows"`
				Bad  []string `json:"bad"`
			}
			u.js(overlap, &res)
			if res.Rows == 0 || len(res.Bad) > 0 {
				u.Errorf("ширина %d: строк %d, ключ наезжает на заголовок: %v", w, res.Rows, res.Bad)
			}
		}
	})
}
