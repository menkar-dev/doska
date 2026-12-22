//go:build ui

package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// lang переключает язык страницы; действует со следующего открытия.
func (u *U) lang(l string) { u.js(`document.cookie = "tb_lang=`+l+`; path=/"`, nil) }

// shotDir — каталог снимков из окружения (DOSKA265_SHOTS); пусто — снимки не нужны.
func shotDir() string {
	dir := os.Getenv("DOSKA265_SHOTS")
	if dir != "" {
		os.MkdirAll(dir, 0o755)
	}
	return dir
}

// Поле меток без совпадений объясняет, почему список пуст; скрытая метка отвечает как несуществующая.
func TestBrowserLabelNoMatchDOSKA263(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.project("beta", "Beta")
		d := u.task("alpha", "Visible", map[string]any{"tags": []string{"docs"}, "create_labels": true})
		u.task("beta", "Elsewhere", map[string]any{"tags": []string{"covert"}, "create_labels": true})
		v := u.person("vera")
		if err := u.st.SetMember(context.Background(), "alpha", v.ID, store.RoleEditor); err != nil {
			t.Fatal(err)
		}
		const row = `.fr[data-field=tags]`
		note := func() string { return u.jsStr(`document.querySelector("` + row + ` .yt-pop .note").textContent`) }
		openPop := func() {
			u.open("/browse/" + d.Handle())
			u.clickUntil(row, "метки", `!!document.querySelector("`+row+` .yt-pop .q")`)
		}
		u.loginUser("vera", "vera-password-1")
		for lang, want := range map[string]string{
			"en": "Nothing found. New labels are created by someone who sees all projects.",
			"ru": "Ничего не найдено. Новые метки создаёт тот, кто видит все проекты.",
		} {
			u.lang(lang)
			openPop()
			if got := note(); got != "" {
				t.Errorf("%s: пояснение при полном списке: %q", lang, got)
			}
			for _, q := range []string{"nosuchxx", "covert"} {
				u.fill(row+` .yt-pop .q`, q)
				u.wait("пояснение", `document.querySelector("`+row+` .yt-pop .note").textContent !== ""`)
				if got := note(); got != want {
					t.Errorf("%s, %s: %q", lang, q, got)
				}
			}
			if dir := shotDir(); dir != "" {
				for _, dark := range []bool{false, true} {
					u.dark(dark)
					u.shot(filepath.Join(dir, "263-"+lang+map[bool]string{false: "-light", true: "-dark"}[dark]+".png"), 375)
				}
				u.dark(false)
				u.viewport(1280, 900)
			}
			u.fill(row+` .yt-pop .q`, "doc")
			u.wait("пояснение ушло", `document.querySelector("`+row+` .yt-pop .note").textContent === ""`)
			u.key("Escape")
		}
		u.lang("en")
		u.open("/")
		u.logout()

		// Кто видит всё, вместо пояснения получает пункт создания.
		u.login()
		openPop()
		u.fill(row+` .yt-pop .q`, "nosuchxx")
		u.wait("пункт создания", `!!document.querySelector("`+row+` .yt-pop .opt.free")`)
		if got := note(); got != "" || !strings.Contains(u.text(row+` .yt-pop .opt.free`), "create label") {
			t.Errorf("у администратора: %q", got)
		}
	})
}
