//go:build ui

package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// tn в браузере выбирает ту же форму числа, что trn на сервере, у каждого ключа скриптов с формами.
func TestBrowserPluralFormsDOSKA176(t *testing.T) {
	src, err := webFS.ReadFile("web/static/i18n.js")
	if err != nil {
		t.Fatal(err)
	}
	var scripts []string
	for f := range staticScripts(t) {
		scripts = append(scripts, "/static/"+f)
	}
	want := map[string]map[int]string{
		i18n.LangEN: {0: "other", 1: "one", 2: "other", 5: "other", 11: "other", 21: "other"},
		i18n.LangRU: {0: "many", 1: "one", 2: "few", 5: "many", 11: "many", 21: "one", 22: "few", 112: "many"},
	}
	uiTest(t, func(u *U) {
		u.login()
		load := func(lang, catalog string) {
			u.js(fmt.Sprintf("document.documentElement.lang = %s; document.body.dataset.i18n = %s;", jsq(lang), jsq(catalog)), nil)
			u.js(string(src), nil)
		}
		keys := 0
		for lang, forms := range want {
			load(lang, jsMessages(lang, scripts, nil))
			for k := range i18n.Catalogs[i18n.LangEN] {
				base, plural := strings.CutSuffix(k, ".one")
				if !plural || !strings.HasPrefix(k, jsPrefix) {
					continue
				}
				keys++
				for n, form := range forms {
					exp := i18n.Catalogs[lang][base+"."+form]
					for _, a := range []string{fmt.Sprint(n), "A", "B"} {
						exp = strings.Replace(exp, "%s", a, 1)
					}
					if got := u.jsStr(fmt.Sprintf(`tn(%s, %d, "A", "B")`, jsq(base), n)); got != exp {
						u.Errorf("%s %s %d: %q, нужно %q", lang, base, n, got, exp)
					}
				}
			}
		}
		if keys < 20 {
			u.Errorf("проверено ключей с формами: %d", keys)
		}
		cat, _ := json.Marshal(map[string]string{"js.z.one": "%s x", "js.z.other": "%s xs"})
		load(i18n.LangRU, string(cat))
		if got := u.jsStr(`[1, 2, 5, "1"].map((n) => tn("js.z", n)).join()`); got != "1 x,2 xs,5 xs,1 x" {
			u.Errorf("откат на английскую форму: %q", got)
		}
	})
}
