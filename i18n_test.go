package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

var cyrillic = regexp.MustCompile(`[\x{0400}-\x{04FF}]`)

// DOSKA-37: русский каталог содержит ровно те же ключи, что английский, и с
// тем же числом подстановок — иначе язык молча теряет строки.
func TestI18nCatalogParity(t *testing.T) {
	en, ru := catalogs[langEN], catalogs[langRU]
	for k := range en {
		if _, ok := ru[k]; !ok {
			t.Errorf("ключа %q нет в ru.json", k)
		}
	}
	verb := regexp.MustCompile(`%[sd]`)
	for k, v := range ru {
		e, ok := en[k]
		if !ok {
			t.Errorf("ключа %q нет в en.json", k)
			continue
		}
		if len(verb.FindAllString(e, -1)) != len(verb.FindAllString(v, -1)) {
			t.Errorf("%q: число подстановок в en и ru разное", k)
		}
		if cyrillic.MatchString(e) {
			t.Errorf("%q: кириллица в английском каталоге", k)
		}
	}
}

func i18nServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	st, err := OpenStore(":memory:", 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	// Задача со всеми полями блока meta: на пустой базе страницы списков не рисуют ни одной строки,
	// и проверка «нет кириллицы» прошла бы вхолостую.
	if _, err := st.CreateVersion(context.Background(), "infra", VersionInput{Name: ptr("1.0")}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(context.Background(), NewTask{Title: "Seeded", Project: "infra", Sprint: "", FixVersion: "1.0",
		Assignee: "claude", Tags: []string{"ui"}, CreateLabels: true, Due: "2030-01-01", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("t", 24)
	h, err := newHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: tok})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return srv, tok
}

func i18nGet(t *testing.T, srv *httptest.Server, tok, path, lang string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if lang != "" {
		req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// i18nTranslated — страницы, целиком переведённые на каталог. Список растёт
// вместе с подзадачами DOSKA-37; здесь же — проверка «нет кириллицы при en».
// Доска и статус пока несут русские подписи общих блоков (фильтры, бейджи) — это DOSKA-79;
// /search и /sprints/plan с задачами рисуют блок meta и подписи статусов из сида — DOSKA-79 и DOSKA-84,
// их добавить сюда вместе с этими подзадачами.
var i18nTranslated = []string{"/login"}

// i18nAllPages — все страницы интерфейса: у каждой шапка и подвал (layout) уже переведены.
var i18nAllPages = []string{"/", "/backlog", "/dashboard", "/status", "/search", "/sprints", "/sprints/plan",
	"/releases", "/reports", "/roadmap", "/activity", "/inbox", "/settings"}

func TestI18nLayoutChromeInEnglish(t *testing.T) {
	srv, tok := i18nServer(t)
	for _, p := range i18nAllPages {
		_, body := i18nGet(t, srv, tok, p, "")
		body = strings.ReplaceAll(body, `data-owner="`+owner+`"`, "")
		i, j := strings.Index(body, "<main"), strings.Index(body, "</main>")
		if i < 0 || j < i {
			t.Fatalf("%s: нет <main>", p)
		}
		if chrome := body[:i] + body[j:]; cyrillic.MatchString(chrome) {
			t.Errorf("%s: кириллица в шапке или подвале: %q", p, cyrillic.FindString(chrome))
		}
	}
}

func TestI18nNoCyrillicInEnglishPages(t *testing.T) {
	srv, tok := i18nServer(t)
	for _, p := range i18nTranslated {
		auth := tok
		if p == "/login" {
			auth = ""
		}
		for _, lang := range []string{"", "en"} { // без куки — тоже английский
			code, body := i18nGet(t, srv, auth, p, lang)
			if code != 200 {
				t.Fatalf("%s: код %d", p, code)
			}
			// Имя владельца («владелец») — идентификатор автора в данных, не подпись.
			body = strings.ReplaceAll(body, `data-owner="`+owner+`"`, "")
			if m := cyrillic.FindString(body); m != "" {
				i := strings.Index(body, m)
				t.Errorf("%s (lang=%q): кириллица в странице: …%s…", p, lang, body[max(0, i-60):min(len(body), i+60)])
			}
			if !strings.Contains(body, `<html lang="en"`) {
				t.Errorf("%s: нет lang=en", p)
			}
		}
	}
}

func TestI18nRussianCatalogIsUsed(t *testing.T) {
	srv, tok := i18nServer(t)
	_, body := i18nGet(t, srv, tok, "/", "ru")
	for _, want := range []string{`<html lang="ru"`, "Бэклог", "Выйти", "Горячие клавиши"} {
		if !strings.Contains(body, want) {
			t.Errorf("ru: нет %q", want)
		}
	}
	_, login := i18nGet(t, srv, "", "/login", "ru")
	if !strings.Contains(login, "Токен доступа") {
		t.Errorf("ru: страница входа не переведена")
	}
	// Каталог для скриптов едет в data-атрибуте тега body (HTML-экранированный JSON).
	if !strings.Contains(body, `data-i18n="{`) || !strings.Contains(body, "js.help.help") {
		t.Errorf("нет каталога для JS в странице")
	}
	_, en := i18nGet(t, srv, tok, "/", "")
	if strings.Contains(en, "js.help.help&#34;:&#34;эта") {
		t.Errorf("английская страница несёт русский каталог")
	}
}

func TestI18nSwitchCookie(t *testing.T) {
	srv, _ := i18nServer(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.PostForm(srv.URL+"/lang", url.Values{"lang": {"ru"}, "next": {"/login?x=1"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login?x=1" {
		t.Fatalf("переключение: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	var got *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == langCookie {
			got = c
		}
	}
	if got == nil || got.Value != "ru" {
		t.Fatalf("кука языка: %+v", got)
	}
	// Чужой язык и чужой адрес не принимаются.
	resp, _ = client.PostForm(srv.URL+"/lang", url.Values{"lang": {"xx"}, "next": {"//evil.example"}})
	resp.Body.Close()
	if len(resp.Cookies()) != 0 || resp.Header.Get("Location") != "/" {
		t.Errorf("мусор принят: куки %v, адрес %q", resp.Cookies(), resp.Header.Get("Location"))
	}
}

func TestI18nFormatsByLocale(t *testing.T) {
	c := common{Lang: langEN}
	if got := c.Date("2026-12-04"); got != "Dec 4, 2026" {
		t.Errorf("en: %q", got)
	}
	c.Lang = langRU
	if got := c.Date("2026-12-04"); got != "04.12.2026" {
		t.Errorf("ru: %q", got)
	}
	if tr(langRU, "нет.такого") != "нет.такого" || tr(langRU, "nav.unread", 3) != "непрочитанных: 3" {
		t.Errorf("откат/подстановка")
	}
}

// Скрипты, переведённые на каталог, не содержат русских строк вне комментариев.
// Список растёт с подзадачами DOSKA-37 (app.js, issue.js, … — DOSKA-79).
func TestI18nTranslatedScriptsHaveNoCyrillicStrings(t *testing.T) {
	for _, f := range []string{"keys.js", "i18n.js"} {
		raw, err := webFS.ReadFile("web/static/" + f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if c := strings.Index(line, "//"); c >= 0 && !strings.Contains(line[:c], `"`) {
				line = line[:c]
			}
			if cyrillic.MatchString(line) {
				t.Errorf("%s:%d: кириллица вне комментария: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
