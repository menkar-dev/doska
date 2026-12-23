package web

// адреса задач вида /browse/KEY и подписи «KEY Название» вместо голых номеров.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// browseEnv — сервер вместе с хранилищем: тесту нужны и страницы, и данные.
func browseEnv(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	srv, st := newSecureServer(t)
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	return srv, st
}

func inProject(n *store.NewTask) { n.Project = "infra" }

func TestBrowseRouting(t *testing.T) {
	srv, st := browseEnv(t)
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "release", Prefix: store.Ptr("rel"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	a := store.Mk(t, st, "Первая задача", inProject)
	if _, err := st.Update(ctx, a, store.Patch{Project: store.Ptr("release"), Author: "test"}); err != nil { // INF-1 → REL-1
		t.Fatal(err)
	}
	ck := login(t, srv)
	get := func(path string) (int, string, string) {
		resp, body := do(t, "GET", srv.URL+path, "", withCk(ck))
		return resp.StatusCode, resp.Header.Get("Location"), body
	}
	for _, p := range []string{"/browse/REL-1", "/browse/rel-1"} {
		if code, _, body := get(p); code != 200 || !strings.Contains(body, "Первая задача") {
			t.Errorf("%s: %d", p, code)
		}
	}
	for _, p := range []string{"/browse/INF-1", "/browse/inf-1", "/browse/" + store.Itoa(a), "/t/" + store.Itoa(a), "/t/INF-1", "/t/rel-1"} {
		if code, loc, _ := get(p); code != 301 || loc != "/browse/REL-1" {
			t.Errorf("%s: %d → %q, ждали 301 /browse/REL-1", p, code, loc)
		}
	}
	if code, loc, _ := get("/t/" + store.Itoa(a) + "?x=1"); code != 301 || loc != "/browse/REL-1?x=1" {
		t.Errorf("запрос не сохранён: %d %q", code, loc)
	}
	for _, p := range []string{"/browse/REL-99", "/browse/NOPE-1", "/browse/9999", "/t/9999", "/t/NOPE-1"} {
		if code, _, _ := get(p); code != 404 {
			t.Errorf("%s: %d, ждали 404", p, code)
		}
	}
	// Задача без проекта ключа не имеет: открывается по номеру.
	free := store.Mk(t, st, "Без проекта")
	if code, _, _ := get("/browse/" + store.Itoa(free)); code != 200 {
		t.Errorf("без проекта: %d", code)
	}
	if code, loc, _ := get("/t/" + store.Itoa(free)); code != 301 || loc != "/browse/"+store.Itoa(free) {
		t.Errorf("/t/ без проекта: %d %q", code, loc)
	}
}

func TestBrowseLinksOnEveryPage(t *testing.T) {
	srv, st := browseEnv(t)
	ctx := context.Background()
	a := store.Mk(t, st, "Ссылочная", inProject)
	b := store.Mk(t, st, "Блокер задачи", inProject)
	store.Must(t, st.Link(ctx, a, "blocked_by", b, "test"))
	ck := login(t, srv)
	for _, p := range []string{"/", "/backlog", "/search?q=%D0%A1%D1%81%D1%8B%D0%BB", "/dashboard", "/browse/INF-1", "/roadmap?project=infra"} {
		_, body := do(t, "GET", srv.URL+p, "", withCk(ck))
		if strings.Contains(body, `href="/t/`) {
			t.Errorf("%s: остался адрес /t/", p)
		}
	}
	_, board := do(t, "GET", srv.URL+"/backlog", "", withCk(ck))
	if !strings.Contains(board, `href="/browse/INF-1"`) {
		t.Error("бэклог: нет ссылки /browse/INF-1")
	}
	// Подсказка «заблокирована» в строке и «Blocked by» на странице — ключ и название.
	want := `href="/browse/INF-2" title="Blocked by INF-2 Блокер задачи">Blocked by <span class="blk-key">INF-2</span> Блокер задачи</a>`
	if !strings.Contains(board, want) {
		t.Errorf("карточка: нет %s", want)
	}
	_, page := do(t, "GET", srv.URL+"/browse/INF-1", "", withCk(ck))
	if !strings.Contains(page, want) || strings.Contains(page, ">#2<") {
		t.Errorf("страница: Blocked by без названия")
	}
	// Журнал события связи и ошибка цикла — тоже ключ и название.
	log := store.LogText(t, st, a)
	if !strings.Contains(log, "blocked by INF-2 «Блокер задачи»") {
		t.Errorf("журнал: %s", log)
	}
	err := st.Link(ctx, b, "blocked_by", a, "test")
	if err == nil || !strings.Contains(err.Error(), "INF-1 «Ссылочная»") || strings.Contains(err.Error(), "#1") {
		t.Errorf("ошибка цикла: %v", err)
	}
}

func TestBrowseInboxAndActivityLinks(t *testing.T) {
	srv, st := browseEnv(t)
	a := store.Mk(t, st, "Обсуждаемая", inProject)
	if _, err := st.Comment(context.Background(), a, "claude-a", "@"+store.Owner()+" посмотрите"); err != nil {
		t.Fatal(err)
	}
	ck := login(t, srv)
	for _, p := range []string{"/inbox?all=1", "/activity"} {
		_, body := do(t, "GET", srv.URL+p, "", withCk(ck))
		if !strings.Contains(body, `href="/browse/INF-1`) || strings.Contains(body, `href="/t/`) {
			t.Errorf("%s: ссылки не на /browse/KEY", p)
		}
		if !strings.Contains(body, "INF-1 · Обсуждаемая") {
			t.Errorf("%s: нет «ключ · название»", p)
		}
	}
}

// newTestRefs — справочник ссылок на базе хранилища, как у шаблонов.
func newTestRefs(st *store.Store) *mdRefs {
	return &mdRefs{
		key: func(id int64) (string, string, bool) { return store.TaskInfo(context.Background(), st.DB, id) },
		prefix: func(p string) bool {
			var n int
			st.DB.QueryRow(`SELECT COUNT(*) FROM projects WHERE prefix = ?`, p).Scan(&n)
			return n > 0
		},
	}
}

func TestMarkdownTaskRefs(t *testing.T) {
	_, st := browseEnv(t)
	long := "Очень длинное название задачи, которое точно не поместится в подпись целиком и будет обрезано"
	a := store.Mk(t, st, "Короткая", inProject)
	b := store.Mk(t, st, long, inProject)
	free := store.Mk(t, st, "Без ключа")
	refs := newTestRefs(st)
	got := string(renderMarkdownRefs("см. #"+store.Itoa(a)+" и (#"+store.Itoa(b)+")", refs))
	if !strings.Contains(got, `<a href="/browse/INF-1" title="Короткая">INF-1 Короткая</a>`) {
		t.Errorf("#id → ключ и название: %s", got)
	}
	if !strings.Contains(got, `title="`+long+`"`) || !strings.Contains(got, "INF-2 Очень длинное") || !strings.Contains(got, "…</a>") {
		t.Errorf("длинное название: обрезка в тексте, полное в подсказке: %s", got)
	}
	if got := string(renderMarkdownRefs("#"+store.Itoa(free), refs)); !strings.Contains(got, `href="/browse/`+store.Itoa(free)+`"`) {
		t.Errorf("без ключа: %s", got)
	}
	if got := string(renderMarkdownRefs("#9999 нет такой", refs)); strings.Contains(got, "<a") {
		t.Errorf("несуществующий номер стал ссылкой: %s", got)
	}
	// Голые ключи: только существующие префиксы, не в коде, не внутри слов, путей и ссылок.
	cases := map[string]string{
		"см. INF-1 и INF-2.":             `см. <a href="/browse/INF-1">INF-1</a> и <a href="/browse/INF-2">INF-2</a>.`,
		"NOPE-1 не проект, UTF-8 тоже":   "NOPE-1 не проект, UTF-8 тоже",
		"в `INF-1` код":                  "в <code>INF-1</code> код",
		"[текст INF-1](http://x/INF-1)":  `<a href="http://x/INF-1" rel="noopener noreferrer" target="_blank">текст INF-1</a>`,
		"http://x/INF-1":                 `<a href="http://x/INF-1" rel="noopener noreferrer" target="_blank">http://x/INF-1</a>`,
		"AINF-1 и INF-1x и src/INF-1":    "AINF-1 и INF-1x и src/INF-1",
		"inf-1 строчными не размечается": "inf-1 строчными не размечается",
	}
	for in, want := range cases {
		if out := string(renderMarkdownRefs(in, refs)); out != "<p>"+want+"</p>" {
			t.Errorf("%q →\n%s\nждали <p>%s</p>", in, out, want)
		}
	}
	block := string(renderMarkdownRefs("```\nINF-1 и #"+store.Itoa(a)+"\n```", refs))
	if strings.Contains(block, "<a") {
		t.Errorf("ссылка в блоке кода: %s", block)
	}
}

// Страница задачи отдаёт markdown описания с живыми ссылками на связанные задачи.
func TestBrowseDescriptionRefs(t *testing.T) {
	srv, st := browseEnv(t)
	a := store.Mk(t, st, "Первая", inProject)
	store.Mk(t, st, "Вторая", func(n *store.NewTask) {
		n.Project = "infra"
		n.Description = "зависит от #" + store.Itoa(a) + " и INF-1"
	})
	ck := login(t, srv)
	_, page := do(t, "GET", srv.URL+"/browse/INF-2", "", withCk(ck))
	if !strings.Contains(page, `<a href="/browse/INF-1" title="Первая">INF-1 Первая</a>`) || !strings.Contains(page, `<a href="/browse/INF-1">INF-1</a>`) {
		t.Errorf("описание: нет ссылок на INF-1")
	}
}
