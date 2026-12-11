package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func histServer(t *testing.T, w *histWorld) *httptest.Server {
	t.Helper()
	h, err := newHandler(w.s, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func histGet(t *testing.T, srv *httptest.Server, path, lang string, want int) (string, *http.Response) {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	if lang != "" {
		req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("GET %s: %d, ждали %d: %.300s", path, resp.StatusCode, want, b)
	}
	return string(b), resp
}

func TestSprintHistoryPage(t *testing.T) {
	w := histSetup(t)
	srv := histServer(t, w)
	base := "/sprints/" + itoa(w.sp.ID)

	for _, lang := range []string{"ru", "en"} {
		body, _ := histGet(t, srv, base, lang, 200)
		for _, s := range []string{"Спринт 1", "Починить Кириллицу в поиске", "Хвост спринта", "Отменённая", `href="/sprints"`} {
			if !strings.Contains(body, s) {
				t.Errorf("%s: нет %q", lang, s)
			}
		}
		if lang == "ru" && (!strings.Contains(body, "Не сделано") || !strings.Contains(body, "сейчас в")) {
			t.Error("ru: нет подписей групп")
		}
		if lang == "en" && !strings.Contains(body, "Not done") {
			t.Error("en: нет подписей групп")
		}
		// Хвост ведёт на спринт, куда уехал; задача — на свою страницу.
		if !strings.Contains(body, "Спринт 1 (continued)") {
			t.Errorf("%s: нет места хвоста", lang)
		}
	}

	// Адрес хранит отбор; соседние ссылки его сохраняют, выбор спринта переадресует с ним же.
	body, _ := histGet(t, srv, base+"?q=%D0%BA%D0%B8%D1%80%D0%B8%D0%BB%D0%BB%D0%B8%D1%86%D1%83&project=infra", "ru", 200)
	if !strings.Contains(body, "Починить Кириллицу") || strings.Contains(body, "Хвост спринта") || strings.Contains(body, "Вторая сделанная") {
		t.Error("отбор по запросу не применился")
	}
	if !strings.Contains(body, "Показано 1 из 4") {
		t.Error("нет счётчика отобранного")
	}
	_, resp := histGet(t, srv, base+"?sprint=999&q=x", "ru", 303)
	if loc := resp.Header.Get("Location"); loc != "/sprints/999?q=x" {
		t.Errorf("переход по выбору: %q", loc)
	}
	histGet(t, srv, "/sprints/999", "ru", 404)
	histGet(t, srv, "/sprints/abc", "ru", 404)

	// Незакрытый — на страницу спринтов.
	open := mkSprint(t, w.s, "infra", "Открытый", 0)
	_, resp = histGet(t, srv, "/sprints/"+itoa(open.ID), "", 303)
	if resp.Header.Get("Location") != "/sprints" {
		t.Errorf("незакрытый: %q", resp.Header.Get("Location"))
	}
}

func TestClosedSprintsListPage(t *testing.T) {
	w := histSetup(t)
	srv := histServer(t, w)
	body, _ := histGet(t, srv, "/sprints", "ru", 200)
	if !regexp.MustCompile(`<a href="/sprints/`+itoa(w.sp.ID)+`">Спринт 1</a>`).MatchString(body) || !strings.Contains(body, `name="cq"`) {
		t.Error("список закрытых без ссылки и поиска")
	}
	if strings.Contains(body, `<details class="closed-sprints" id="closed" open`) {
		t.Error("блок раскрыт без поиска")
	}
	body, _ = histGet(t, srv, "/sprints?cq=%D0%BA%D0%B8%D1%80%D0%B8%D0%BB%D0%BB%D0%B8%D1%86%D1%83", "ru", 200)
	if !strings.Contains(body, `id="closed" open`) || !strings.Contains(body, "Починить Кириллицу") {
		t.Error("поиск по задаче не показал находку в раскрытом блоке")
	}
	body, _ = histGet(t, srv, "/sprints?cq=zzzz", "ru", 200)
	if !strings.Contains(body, "Ничего не найдено") {
		t.Error("пустой результат без текста")
	}
}

func TestTaskPageLinksClosedSprint(t *testing.T) {
	w := histSetup(t)
	srv := histServer(t, w)
	body, _ := histGet(t, srv, "/browse/"+handleOf(t, w, w.a), "ru", 200)
	if !strings.Contains(body, `href="/sprints/`+itoa(w.sp.ID)+`"`) {
		t.Error("закрытый спринт в карточке задачи не ссылка")
	}
}

func handleOf(t *testing.T, w *histWorld, id int64) string {
	t.Helper()
	tk, err := w.s.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tk.Handle()
}
