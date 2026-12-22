//go:build ui

package web

import (
	"context"
	"os"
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

// Участнику поле меток предлагает любую метку доски и создание новой; поле без создания при пустом поиске это говорит.
func TestBrowserLabelNoMatchDOSKA263(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.project("beta", "Beta")
		d := u.task("alpha", "Visible", map[string]any{"tags": []string{"docs"}, "create_labels": true})
		u.task("beta", "Elsewhere", map[string]any{"tags": []string{"faraway"}, "create_labels": true})
		v := u.person("vera")
		if err := u.st.SetMember(context.Background(), "alpha", v.ID, store.RoleEditor); err != nil {
			t.Fatal(err)
		}
		u.loginUser("vera", "vera-password-1")
		openPop := func(row string) {
			u.open("/browse/" + d.Handle())
			u.clickUntil(row, "список", `!!document.querySelector("`+row+` .yt-pop .q")`)
		}
		const tags, project = `.fr[data-field=tags]`, `.fr[data-field=project]`
		openPop(tags)
		u.fill(tags+` .yt-pop .q`, "faraway")
		u.wait("метка закрытого проекта", `!!document.querySelector("`+tags+` .yt-pop .opt[data-value=faraway]:not([hidden]):not(.free)")`)
		u.fill(tags+` .yt-pop .q`, "nosuchxx")
		u.wait("пункт создания", `!!document.querySelector("`+tags+` .yt-pop .opt.free")`)
		for lang, want := range map[string]string{"en": "Nothing found", "ru": "Ничего не найдено"} {
			u.lang(lang)
			openPop(project)
			u.fill(project+` .yt-pop .q`, "nosuchxx")
			u.wait("пояснение", `document.querySelector("`+project+` .yt-pop .note[role=status]").textContent === `+jsq(want))
		}
	})
}
