package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

func histServer(t *testing.T, w *store.HistWorld) *httptest.Server {
	t.Helper()
	h, err := newEnrollingHandler(w.S, nil, Config{AllowedHosts: []string{"*"}})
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
	w := store.HistSetup(t)
	srv := histServer(t, w)
	base := "/sprints/" + store.Itoa(w.Sp.ID)

	for _, lang := range []string{"ru", "en"} {
		body, _ := histGet(t, srv, base, lang, 200)
		for _, s := range []string{"Спринт 1", "Починить Кириллицу в поиске", "Хвост спринта", "Отменённая", `href="/sprints"`} {
			if !strings.Contains(body, s) {
				t.Errorf("%s: нет %q", lang, s)
			}
		}
		if lang == "ru" && (!strings.Contains(body, "Не сделано") || !strings.Contains(body, "сейчас:")) {
			t.Error("ru: нет подписей групп")
		}
		if lang == "en" && !strings.Contains(body, "Not completed") {
			t.Error("en: нет подписей групп")
		}
		// Хвост ведёт на спринт, куда уехал; задача — на свою страницу.
		if !strings.Contains(body, "Спринт 1 (continued)") {
			t.Errorf("%s: нет места хвоста", lang)
		}
	}

	// Адрес хранит отбор; соседние ссылки его сохраняют, выбор спринта переадресует с ним же.
	body, _ := histGet(t, srv, base+"?iq=%D0%BA%D0%B8%D1%80%D0%B8%D0%BB%D0%BB%D0%B8%D1%86%D1%83&project=infra", "ru", 200)
	if !strings.Contains(body, "Починить Кириллицу") || strings.Contains(body, "Хвост спринта") || strings.Contains(body, "Вторая сделанная") {
		t.Error("отбор по запросу не применился")
	}
	if !strings.Contains(body, "Показано 1 из 4") {
		t.Error("нет счётчика отобранного")
	}
	_, resp := histGet(t, srv, base+"?sprint=999&iq=x", "ru", 303)
	if loc := resp.Header.Get("Location"); loc != "/sprints/999?iq=x" {
		t.Errorf("переход по выбору: %q", loc)
	}
	// ?sprint=plan не уводит на /sprints/plan: только число.
	body, _ = histGet(t, srv, base+"?sprint=plan", "ru", 200)
	histGet(t, srv, "/sprints/999", "ru", 404)
	histGet(t, srv, "/sprints/abc", "ru", 404)

	// Незакрытый — на страницу спринтов.
	open := store.MkSprint(t, w.S, "infra", "Открытый", 0)
	_, resp = histGet(t, srv, "/sprints/"+store.Itoa(open.ID), "", 303)
	if resp.Header.Get("Location") != "/sprints" {
		t.Errorf("незакрытый: %q", resp.Header.Get("Location"))
	}
}

func TestClosedSprintsListPage(t *testing.T) {
	w := store.HistSetup(t)
	srv := histServer(t, w)
	body, _ := histGet(t, srv, "/sprints", "ru", 200)
	if !regexp.MustCompile(`<a href="/sprints/`+store.Itoa(w.Sp.ID)+`">Спринт 1</a>`).MatchString(body) || !strings.Contains(body, `name="cq"`) {
		t.Error("список закрытых без ссылки и поиска")
	}
	if strings.Contains(body, `<details class="closed-sprints" id="closed" open`) {
		t.Error("блок раскрыт без поиска")
	}
	if !strings.Contains(body, `href="/sprints?closed=1#closed"`) {
		t.Error("в верхней панели нет ссылки на закрытые спринты")
	}
	if b, _ := histGet(t, srv, "/sprints?closed=1", "ru", 200); !strings.Contains(b, `id="closed" open`) {
		t.Error("closed=1 не раскрывает блок")
	}
	body, _ = histGet(t, srv, "/sprints?cq=%D0%BA%D0%B8%D1%80%D0%B8%D0%BB%D0%BB%D0%B8%D1%86%D1%83", "ru", 200)
	if !strings.Contains(body, `<span class="chip ok">сделано</span>`) {
		t.Error("у находки нет исхода в спринте")
	}
	if !strings.Contains(body, `id="closed" open`) || !strings.Contains(body, "Починить Кириллицу") {
		t.Error("поиск по задаче не показал находку в раскрытом блоке")
	}
	body, _ = histGet(t, srv, "/sprints?cq=zzzz", "ru", 200)
	if !strings.Contains(body, "Ничего не найдено") {
		t.Error("пустой результат без текста")
	}
}

func TestTaskPageLinksClosedSprint(t *testing.T) {
	w := store.HistSetup(t)
	srv := histServer(t, w)
	body, _ := histGet(t, srv, "/browse/"+handleOf(t, w, w.A), "ru", 200)
	if !strings.Contains(body, `href="/sprints/`+store.Itoa(w.Sp.ID)+`"`) {
		t.Error("закрытый спринт в карточке задачи не ссылка")
	}
}

func handleOf(t *testing.T, w *store.HistWorld, id int64) string {
	t.Helper()
	tk, err := w.S.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tk.Handle()
}

// «Раньше / Позже» несут отбор целиком: кириллица и несколько параметров, ссылка закодирована один раз.
func TestSprintHistoryNeighbourLinksKeepFilter(t *testing.T) {
	w := store.HistSetup(t)
	ctx := context.Background()
	cont := store.MustSprintID(t, w.S, "Спринт 1 (continued)")
	if _, err := w.S.StartSprint(ctx, cont, store.SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	w.S.Now = func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local) }
	if _, err := w.S.CompleteSprint(ctx, cont, store.CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	srv := histServer(t, w)
	body, _ := histGet(t, srv, "/sprints/"+store.Itoa(cont)+"?iq=%D0%BA%D0%B8%D1%80&project=infra&assignee=alice", "ru", 200)
	want := `href="/sprints/` + store.Itoa(w.Sp.ID) + `?assignee=alice&amp;iq=%d0%ba%d0%b8%d1%80&amp;project=infra"`
	if !strings.Contains(strings.ToLower(body), strings.ToLower(want)) {
		i := strings.Index(body, `rel="prev"`)
		t.Fatalf("ссылка «Раньше» не та: %s", body[max(0, i-200):i+20])
	}
}
