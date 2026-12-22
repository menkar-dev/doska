package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func i18nServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	// Задача со всеми полями блока meta: на пустой базе страницы списков не рисуют ни одной строки,
	// и проверка «нет кириллицы» прошла бы вхолостую.
	if _, err := st.CreateVersion(context.Background(), "infra", store.VersionInput{Name: store.Ptr("1.0")}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(context.Background(), store.NewTask{Title: "Seeded", Project: "infra", Sprint: "", FixVersion: "1.0",
		Assignee: "claude", Tags: []string{"ui"}, CreateLabels: true, Due: "2030-01-01", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	// Остальные блоки страниц: спринт (идущий и закрытый), эпик с подзадачей, блокер, комментарий с
	// упоминанием владельца, списание времени — без них списки и отчёты рисуют только пустые состояния.
	ctx := context.Background()
	sp := func(name string, days int) *store.Sprint {
		capacity := 10
		start, end := time.Now().AddDate(0, 0, -days).Format(store.DateLayout), time.Now().AddDate(0, 0, 7).Format(store.DateLayout)
		sp, err := st.CreateSprint(ctx, store.SprintInput{Name: store.Ptr(name), StartDate: &start, EndDate: &end, Capacity: &capacity, Author: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return sp
	}
	old := sp("Sprint old", 14)
	oldPts := 2
	done, err := st.Create(ctx, store.NewTask{Title: "Done", Project: "infra", Sprint: "Sprint old", Points: &oldPts, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.StartSprint(ctx, old.ID, store.SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(ctx, done.ID, store.Patch{Status: store.Ptr("done"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CompleteSprint(ctx, old.ID, store.CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	cur := sp("Sprint cur", 1)
	if _, err := st.StartSprint(ctx, cur.ID, store.SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	sp("Sprint next", 0)
	epic, err := st.Create(ctx, store.NewTask{Title: "Epic", Type: "epic", Project: "infra", Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	pts, hrs := 3, 4.0
	child, err := st.Create(ctx, store.NewTask{Title: "Child", Project: "infra", Parent: epic.ID, Sprint: "current", Assignee: store.Owner(), Points: &pts, Hours: &hrs, Due: "2030-02-02", Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, store.NewTask{Title: "Blocked", Project: "infra", BlockedBy: []int64{child.ID}, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Comment(ctx, child.ID, "claude", "Hello @"+store.Owner()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LogWork(ctx, child.ID, store.LogWorkInput{Time: "1h 30m", Comment: "work", Author: "claude"}); err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("t", 24)
	h, err := newTestHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: tok})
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

// i18nTranslated — страницы, целиком переведённые на каталог: при английском языке
// в них нет кириллицы.
var i18nTranslated = []string{"/login", "/", "/backlog", "/dashboard", "/status", "/search", "/search?jql=project%3Dinfra",
	"/sprints", "/sprints/plan", "/releases", "/reports", "/roadmap", "/activity", "/inbox", "/settings", "/settings/projects/infra", "/settings/workspace", "/browse/INF-1", "/browse/INF-2", "/browse/INF-3", "/browse/INF-4", "/browse/INF-5", "/inbox?all=1", "/dashboard?assignee=claude",
	"/settings/users", "/settings/permissions", "/account", "/roadmap?project=infra&closed=1", "/status?project=infra", "/reports?project=infra", "/releases?project=infra"}

// i18nAllPages — все страницы интерфейса: у каждой шапка и подвал (layout) переведены.
var i18nAllPages = []string{"/", "/backlog", "/dashboard", "/status", "/search", "/sprints", "/sprints/plan",
	"/releases", "/reports", "/roadmap", "/activity", "/inbox", "/settings", "/settings/projects/infra", "/settings/workspace"}

func TestI18nLayoutChromeInEnglish(t *testing.T) {
	srv, tok := i18nServer(t)
	for _, p := range i18nAllPages {
		_, body := i18nGet(t, srv, tok, p, "")
		body = stripDataCyrillic(body)
		i, j := strings.Index(body, "<main"), strings.Index(body, "</main>")
		if i < 0 || j < i {
			t.Fatalf("%s: нет <main>", p)
		}
		if chrome := body[:i] + body[j:]; i18n.Cyrillic.MatchString(chrome) {
			t.Errorf("%s: кириллица в шапке или подвале: %q", p, i18n.Cyrillic.FindString(chrome))
		}
	}
}

// eventRu — тексты журнала и журнала настроек, которые сервер пишет в базу по-русски: это
// данные, а не интерфейс. Убираем только содержимое .entry-text и .text (тело уведомления).
var eventRu = regexp.MustCompile(`<(div|span) class="(entry-)?text">(<span class="muted">)?[^<]*(</span>)?</(div|span)>`)

// stripDataCyrillic убирает из страницы данные, а не подписи интерфейса, перед проверкой
// «нет кириллицы»: имя владельца и русские тексты событий (eventRu). Исключение точечное.
func stripDataCyrillic(body string) string {
	body = strings.ReplaceAll(body, "<b>миграция</b>", "<b>MIGRATION</b>") // автор записей миграции схемы
	body = strings.ReplaceAll(body, store.Owner(), "OWNER")
	body = strings.ReplaceAll(body, initials(store.Owner()), "OW") // аватар владельца — инициалы его имени
	return eventRu.ReplaceAllString(body, "")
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
			body = stripDataCyrillic(body)
			if m := i18n.Cyrillic.FindString(body); m != "" {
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
	for _, want := range []string{`<html lang="ru"`, "Выйти", "Горячие клавиши", "Backlog"} {
		if !strings.Contains(body, want) {
			t.Errorf("ru: нет %q", want)
		}
	}
	_, login := i18nGet(t, srv, "", "/login", "ru")
	if !strings.Contains(login, "Логин") {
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
	c := common{Lang: i18n.LangEN}
	if got := c.Date("2026-12-04"); got != "Dec 4, 2026" {
		t.Errorf("en: %q", got)
	}
	c.Lang = i18n.LangRU
	if got := c.Date("2026-12-04"); got != "04.12.2026" {
		t.Errorf("ru: %q", got)
	}
	if i18n.Tr(i18n.LangRU, "нет.такого") != "нет.такого" || i18n.Tr(i18n.LangRU, "nav.unread", 3) != "непрочитанных: 3" {
		t.Errorf("откат/подстановка")
	}
}

var rawKeyLike = regexp.MustCompile(`[>"']([a-z]{2,8}\.[a-z0-9_]+(?:\.[a-z0-9_]+)*)[<"']`)

// На обоих языках ни одна страница не показывает голый ключ каталога (нет ключа — tr отдаёт сам ключ),
// а русская версия каждой страницы отвечает 200 и содержит русский текст.
func TestI18nPagesRenderInBothLanguages(t *testing.T) {
	var mu sync.Mutex
	missing := map[string]bool{}
	i18n.TrMissing = func(k string) { mu.Lock(); missing[k] = true; mu.Unlock() }
	t.Cleanup(func() { i18n.TrMissing = nil })
	t.Cleanup(func() {
		// Ключа нет ни в одном каталоге — tr отдал бы его как есть; ловит и составные (cat.+…, prio.%d).
		for k := range missing {
			t.Errorf("на странице запрошен ключ без перевода: %q", k)
		}
	})
	srv, tok := i18nServer(t)
	for _, p := range i18nTranslated {
		if p == "/login" {
			continue
		}
		for _, lang := range []string{"en", "ru"} {
			code, body := i18nGet(t, srv, tok, p, lang)
			if code != 200 {
				t.Errorf("%s (%s): код %d", p, lang, code)
				continue
			}
			if strings.Contains(body, "%!") {
				i := strings.Index(body, "%!")
				t.Errorf("%s (%s): ошибка форматирования сообщения: …%s…", p, lang, body[max(0, i-80):min(len(body), i+40)])
			}
			for _, m := range rawKeyLike.FindAllStringSubmatch(body, -1) {
				if _, ok := i18n.Catalogs[i18n.LangEN][m[1]]; ok {
					t.Errorf("%s (%s): голый ключ %q на странице", p, lang, m[1])
				}
			}
			if lang == "ru" && !i18n.Cyrillic.MatchString(stripDataCyrillic(body)) {
				t.Errorf("%s (ru): нет русского текста", p)
			}
		}
	}
}
