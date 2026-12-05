package main

// Тесты к повторному ревью: доступ (сессии, next, Host, CSRF, лимит, подпись
// владельцем), переходы и категории, метки и процессы на архивных проектах,
// подготовка данных старой схемы.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func login(t *testing.T, srv *httptest.Server) *http.Cookie {
	t.Helper()
	resp, _ := do(t, "POST", srv.URL+"/login", "token="+testToken+"&next=%2F",
		header("Content-Type", "application/x-www-form-urlencoded"))
	for _, c := range resp.Cookies() {
		if c.Name == authCookie {
			return c
		}
	}
	t.Fatalf("вход не выдал cookie: %d", resp.StatusCode)
	return nil
}

func withCk(ck *http.Cookie) reqOpt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value}) }
}

func TestSessionExpiryRevocationAndMCP(t *testing.T) {
	srv, _ := newSecureServer(t)
	ck := login(t, srv)
	if ck.MaxAge != int(sessionTTL/time.Second) || ck.Secure {
		t.Fatalf("cookie: MaxAge %d, Secure %v (по http Secure не ставится)", ck.MaxAge, ck.Secure)
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCk(ck)); resp.StatusCode != 200 {
		t.Fatalf("API с cookie: %d", resp.StatusCode)
	}
	// Cookie интерфейса на /mcp не годится.
	if resp, _ := do(t, "POST", srv.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, withCk(ck),
		header("Content-Type", "application/json"), header("Accept", "application/json, text/event-stream")); resp.StatusCode != 401 {
		t.Fatalf("/mcp с cookie: %d", resp.StatusCode)
	}
	// Выход отзывает сессию на сервере: та же cookie больше не пускает.
	do(t, "POST", srv.URL+"/logout", "", withCk(ck), header("Origin", srv.URL))
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCk(ck)); resp.StatusCode != 401 {
		t.Fatalf("cookie после выхода: %d", resp.StatusCode)
	}
	// Подделка: прежняя статичная cookie, чужая подпись, истёкший срок.
	now := time.Now()
	for name, v := range map[string]string{
		"старая статичная": strings.Repeat("ab", 32),
		"чужая подпись":    sessionCookie("другой-токен-0123456789", "x", now, now.Add(time.Hour)),
		"истекла":          sessionCookie(testToken, "x", now.Add(-48*time.Hour), now.Add(-time.Hour)),
		"срок дальше TTL":  sessionCookie(testToken, "x", now, now.Add(2*sessionTTL)),
	} {
		if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCk(&http.Cookie{Name: authCookie, Value: v})); resp.StatusCode != 401 {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	// Подпись верна и срок не вышел, но сессии нет в базе — не пускает.
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCk(&http.Cookie{Name: authCookie,
		Value: sessionCookie(testToken, strings.Repeat("0", 32), now, now.Add(time.Hour))})); resp.StatusCode != 401 {
		t.Fatalf("неизвестная сессия: %d", resp.StatusCode)
	}
}

func TestSecureCookieBehindProxyOnlyWhenTrusted(t *testing.T) {
	c := Config{Token: testToken}
	r := httptest.NewRequest("POST", "/login", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	if c.secure(r) {
		t.Fatal("X-Forwarded-Proto без TRUST_FORWARDED_PROTO")
	}
	c.TrustForwardedProto = true
	if !c.secure(r) {
		t.Fatal("с TRUST_FORWARDED_PROTO")
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/backlog?x=1":      "/backlog?x=1",
		"/browse/5":              "/browse/5",
		"//evil.example":    "/",
		"/\\evil.example":   "/",
		"/\t/evil.example":  "/",
		"/\n/evil.example":  "/",
		"/\x00x":            "/",
		"/a\\b":             "/",
		"https://evil":      "/",
		"":                  "/",
		"evil.example":      "/",
		"/%2F%2Fevil":       "/%2F%2Fevil", // закодированное браузер не раскроет в путь хоста
		"/settings?wf=2#ab": "/settings?wf=2#ab",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, ждали %q", in, got, want)
		}
	}
}

func TestHostAllowedPortsAndIPv6(t *testing.T) {
	allowed := parseHosts("127.0.0.1:8095, [::1]:8095, ::2, [fe80::1], taskboard.nebula")
	for host, want := range map[string]bool{
		"127.0.0.1:8095":       true,
		"127.0.0.1:9999":       false, // другой порт
		"127.0.0.1":            false,
		"[::1]:8095":           true,
		"[::1]:9000":           false,
		"[::2]:1234":           true, // голый IPv6 — с любым портом
		"[fe80::1]:80":         true,
		"taskboard.nebula:443": true,
		"TASKBOARD.nebula":     true,
		"evil.example:8095":    false,
		"[::3]:8095":           false,
	} {
		if got := hostAllowed(allowed, host); got != want {
			t.Errorf("hostAllowed(%q) = %v, ждали %v", host, got, want)
		}
	}
}

func TestCSRFVariants(t *testing.T) {
	srv, st := newSecureServer(t)
	id := mk(t, st, "цель")
	ck := login(t, srv)
	js := header("Content-Type", "application/json")
	evil := header("Origin", "http://evil.example")
	// Только Origin, без Sec-Fetch-Site (старый браузер, другой клиент).
	if resp, _ := do(t, "POST", srv.URL+"/api/tasks", `{"title":"x"}`, withCk(ck), js, evil); resp.StatusCode != 403 {
		t.Fatalf("POST с чужим Origin без Sec-Fetch-Site: %d", resp.StatusCode)
	}
	// Кросс-сайтовый DELETE.
	if resp, _ := do(t, "DELETE", srv.URL+"/api/labels/x?confirm=0", "", withCk(ck), evil, header("Sec-Fetch-Site", "cross-site")); resp.StatusCode != 403 {
		t.Fatalf("кросс-сайтовый DELETE: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "PATCH", srv.URL+"/api/tasks/"+itoa(id), `{"title":"y"}`, withCk(ck), js, evil); resp.StatusCode != 403 {
		t.Fatalf("PATCH с чужим Origin: %d", resp.StatusCode)
	}
	if tk, _ := st.Get(context.Background(), id); tk.Title != "цель" {
		t.Fatal("отклонённый запрос изменил задачу")
	}
}

func TestLoginAndBearerRateLimit(t *testing.T) {
	st, err := openMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	lim := NewLimiter(3, time.Hour)
	h, err := newHandler(st, nil, Config{Token: testToken, AllowedHosts: []string{srv.Listener.Addr().String()}, Limiter: lim})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.Start()
	t.Cleanup(func() { srv.Close(); st.Close() })
	form := header("Content-Type", "application/x-www-form-urlencoded")
	do(t, "POST", srv.URL+"/login", "token=nope", form)
	do(t, "GET", srv.URL+"/api/tasks", "", bearer("nope"))
	do(t, "GET", srv.URL+"/api/tasks", "", bearer("nope"))
	if resp, _ := do(t, "POST", srv.URL+"/login", "token="+testToken, form); resp.StatusCode != 429 {
		t.Fatalf("после трёх неудач вход: %d, ждали 429", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", bearer(testToken)); resp.StatusCode != 429 {
		t.Fatalf("после трёх неудач Bearer: %d", resp.StatusCode)
	}
	// Ведро пополняется: через час снова можно.
	lim.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", bearer(testToken)); resp.StatusCode != 200 {
		t.Fatalf("после пополнения: %d", resp.StatusCode)
	}
}

func TestBearerCannotSignAsOwner(t *testing.T) {
	srv, st := newSecureServer(t)
	js := header("Content-Type", "application/json")
	for _, body := range []string{`{"title":"x"}`, `{"title":"x","author":"владелец"}`, `{"title":"x","author":" Owner "}`} {
		if resp, out := do(t, "POST", srv.URL+"/api/tasks", body, bearer(testToken), js); resp.StatusCode != 403 {
			t.Fatalf("%s по токену: %d %s", body, resp.StatusCode, out)
		}
	}
	if resp, _ := do(t, "POST", srv.URL+"/api/tasks", `{"title":"x","author":"скрипт"}`, bearer(testToken), js); resp.StatusCode != 201 {
		t.Fatalf("своим именем: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "DELETE", srv.URL+"/api/labels/nope?confirm=0", "", bearer(testToken)); resp.StatusCode != 403 {
		t.Fatalf("DELETE без author по токену: %d", resp.StatusCode)
	}
	// Из интерфейса (cookie) владелец подписывается как обычно.
	ck := login(t, srv)
	if resp, _ := do(t, "POST", srv.URL+"/api/tasks", `{"title":"y","author":"владелец"}`, withCk(ck), js); resp.StatusCode != 201 {
		t.Fatalf("владелец из интерфейса: %d", resp.StatusCode)
	}
	if l := mustList(t, st, Filter{}); len(l) != 2 {
		t.Fatalf("задач %d", len(l))
	}
}

func TestHealthzDoesNotLeak(t *testing.T) {
	skipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	dir := t.TempDir()
	st, err := openFile(t, filepath.Join(dir, "tb.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bk := NewBackups(st, filepath.Join(dir, "backups"), 3)
	// Копия не удалась: каталог снимков — файл.
	os.WriteFile(filepath.Join(dir, "backups"), []byte("x"), 0o600)
	bk.Run(context.Background())
	h, _ := newHandler(st, bk, Config{AllowedHosts: []string{"*"}})
	srv := httptest.NewServer(h)
	defer srv.Close()
	if body := string(call(t, srv, "GET", "/healthz", nil, 200)); body != "degraded\n" {
		t.Fatalf("healthz при неудачной копии: %q", body)
	}
}

// ---------- переходы и категории ----------

func TestCreateOnlyInBacklogStatus(t *testing.T) {
	s, _ := flowStore(t)
	ctx := context.Background()
	for _, st := range []string{"doing", "shipped", "review"} {
		if _, err := s.Create(ctx, NewTask{Title: "x", Project: "strict", Status: st, Author: "test"}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("создание в %s: %v", st, err)
		}
	}
	if _, err := s.Create(ctx, NewTask{Title: "x", Project: "infra", Status: "done", Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("создание сразу в done: %v", err)
	}
	if tk, err := s.Create(ctx, NewTask{Title: "x", Project: "strict", Status: "new", Author: "test"}); err != nil || tk.Status != "new" {
		t.Fatalf("создание в статусе бэклога: %v", err)
	}
}

// Перенос между проектами не обходит процесс: явный статус — только тот, что
// выбран по категории, или один разрешённый шаг от него, и шаг категории
// должен разрешать и процесс, из которого задача уходит.
func TestProjectHopBypassClosed(t *testing.T) {
	s, _ := flowStore(t)
	ctx := context.Background()
	id := mk(t, s, "строгая", inStrict)
	setStatus(t, s, id, "doing")
	infra, strict := "infra", "strict"
	done := "done"
	// doing → (Стандартный) done: в «Строгом» из «Делаем» в done нельзя.
	if _, err := s.Update(ctx, id, Patch{Project: &infra, Status: &done, Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("прыжок с явным done: %v", err)
	}
	if tk, _ := s.Get(ctx, id); tk.Project != "strict" || tk.Status != "doing" {
		t.Fatalf("отказ, а задача изменилась: %+v", tk)
	}
	// Без статуса — по категории; в «Standard» после DOSKA-144 первый активный статус — очередь ready.
	if tk, err := s.Update(ctx, id, Patch{Project: &infra, Author: "test"}); err != nil || tk.Status != "ready" {
		t.Fatalf("перенос по категории: %v %+v", err, tk)
	}
	// Обратно с явным shipped: из «Делаем» (по категории) в shipped нельзя.
	shipped := "shipped"
	if _, err := s.Update(ctx, id, Patch{Project: &strict, Status: &shipped, Author: "test"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("возврат с явным shipped: %v", err)
	}
	// Явный статус, до которого один разрешённый шаг, — можно: doing → review.
	review := "review"
	if tk, err := s.Update(ctx, id, Patch{Project: &strict, Status: &review, Author: "test"}); err != nil || tk.Status != "review" {
		t.Fatalf("возврат с review: %v %+v", err, tk)
	}
}

// Тот же ключ статуса в другом процессе, но другая категория: done_at,
// событие и блокеры — по категории.
func TestSameKeyDifferentCategoryMove(t *testing.T) {
	s, _ := flowStore(t)
	ctx := context.Background()
	in := strictFlow()
	in.Name = "Done — это в работе"
	in.Statuses = []WStatus{{Key: "todo", Label: "Новая", Category: "backlog"}, {Key: "done", Label: "Доводим", Category: "active"},
		{Key: "closed", Label: "Закрыта", Category: "done"}}
	in.Transitions = nil
	w, err := s.CreateWorkflow(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "odd", WorkflowID: w.ID}); err != nil {
		t.Fatal(err)
	}
	blocker := mk(t, s, "блокер", func(n *NewTask) { n.Project = "infra" })
	blocked := mk(t, s, "ждёт", func(n *NewTask) { n.BlockedBy = []int64{blocker} })
	setStatus(t, s, blocker, "done")
	if tk, _ := s.Get(ctx, blocker); tk.DoneAt == "" {
		t.Fatal("done без done_at")
	}
	odd := "odd"
	tk, err := s.Update(ctx, blocker, Patch{Project: &odd, Author: "test"})
	if err != nil || tk.Status != "done" || tk.Category != "active" || tk.DoneAt != "" {
		t.Fatalf("перенос в процесс, где done — active: %v %+v", err, tk)
	}
	if !logHas(t, s, blocker, "Статус: Done → Доводим") {
		t.Fatal("нет события о смене категории при том же ключе")
	}
	if b, _ := s.Get(ctx, blocked); len(b.OpenBlockers) != 1 || !logHas(t, s, blocked, "снова открыт") {
		t.Fatalf("блокер снова открыт, а задача не знает: %+v", b.OpenBlockers)
	}
}

// Смена категории у оставшегося статуса — тоже миграция: снимок и событие на
// каждой карточке.
func TestCategoryChangeOnKeptStatusIsMigration(t *testing.T) {
	s, wf := flowStore(t)
	ctx := context.Background()
	a := mk(t, s, "a", inStrict)
	setStatus(t, s, a, "doing")
	setStatus(t, s, a, "review")
	snaps := 0
	s.Snapshot = func(context.Context) error { snaps++; return nil }
	in := strictFlow()
	in.Statuses[2].Category = "done" // review становится закрытым
	in.DryRun = true
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || len(plan.Moves) != 1 || plan.Moves[0].From != "review" || plan.Moves[0].To != "review" || plan.Moves[0].Count != 1 {
		t.Fatalf("предпросмотр смены категории: %v %+v", err, plan)
	}
	in.DryRun = false
	if plan, err = s.SaveWorkflow(ctx, wf.ID, in); err != nil || plan.Moved != 1 || snaps != 1 {
		t.Fatalf("применение: %v %+v, снимков %d", err, plan, snaps)
	}
	tk, _ := s.Get(ctx, a)
	if tk.DoneAt == "" || tk.Category != "done" || !logHas(t, s, a, "категория «"+categoryLabel("waiting")+"» → «"+categoryLabel("done")+"»") {
		t.Fatalf("после смены категории: %+v", tk)
	}
}

// Карточку перевели между предпросмотром и применением: применение заново
// считает план внутри транзакции и без соответствия ничего не делает.
func TestCardEditedBetweenDryRunAndApply(t *testing.T) {
	s, wf := flowStore(t)
	ctx := context.Background()
	a := mk(t, s, "a", inStrict)
	in := strictFlow()
	in.Statuses = append(in.Statuses[:2:2], in.Statuses[3:]...) // убрать review
	in.Transitions = nil
	in.DryRun = true
	if plan, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil || len(plan.Moves) != 0 {
		t.Fatalf("предпросмотр: в review пусто: %v %+v", err, plan)
	}
	setStatus(t, s, a, "doing")
	setStatus(t, s, a, "review") // агент успел перевести
	in.DryRun = false
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("применение без соответствия для новой карточки: %v", err)
	}
	if w, _ := s.Workflow(ctx, wf.ID); w.Status("review") == nil || status(t, s, a) != "review" {
		t.Fatal("отказ, а процесс или карточка изменились")
	}
}

// ---------- архивные проекты: метки и процессы их не трогают ----------

func TestLabelAndWorkflowOpsSkipArchived(t *testing.T) {
	s, wf := flowStore(t)
	ctx := context.Background()
	live := mk(t, s, "живая", func(n *NewTask) { n.Project = "infra"; n.Tags = []string{"x"}; n.CreateLabels = true })
	arch := mk(t, s, "в архиве", func(n *NewTask) { n.Project = "strict"; n.Tags = []string{"x"} })
	setStatus(t, s, arch, "doing")
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "y", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArchiveProject(ctx, "strict", true, "test"); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Detail(ctx, arch)

	// Слияние: архивная задача не тронута, метка x остаётся ради неё.
	res, err := s.MergeLabel(ctx, "x", "y", "test")
	if err != nil || res.Skipped != 1 {
		t.Fatalf("слияние: %v %+v", err, res)
	}
	if tk, _ := s.Get(ctx, live); strings.Join(tk.Tags, ",") != "y" {
		t.Fatalf("живая после слияния: %v", tk.Tags)
	}
	if tk, _ := s.Get(ctx, arch); strings.Join(tk.Tags, ",") != "x" {
		t.Fatalf("архивная после слияния: %v", tk.Tags)
	}
	// Удаление x: снимать не с кого, кроме архивной — отказ с объяснением.
	if _, err := s.DeleteLabel(ctx, "x", 0, "test"); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("удаление метки архивной задачи: %v", err)
	}
	// Смена категории статуса doing: архивную карточку не трогаем, считаем.
	in := strictFlow()
	in.Statuses[1].Category = "waiting"
	plan, err := s.SaveWorkflow(ctx, wf.ID, in)
	if err != nil || plan.Skipped != 1 || plan.Moved != 0 {
		t.Fatalf("процесс с архивной карточкой: %v %+v", err, plan)
	}
	// Удалить статус с карточкой архивного проекта нельзя.
	in = strictFlow()
	in.Statuses = append(in.Statuses[:1:1], in.Statuses[2:]...)
	in.Transitions = nil
	in.Mapping = map[string]string{"doing": "review"}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("удаление статуса с архивной карточкой: %v", err)
	}
	after, _ := s.Detail(ctx, arch)
	if len(after.Log) != len(before.Log) || after.UpdatedAt != before.UpdatedAt {
		t.Fatal("операции над метками и процессом тронули архивную задачу")
	}
	// Закрытие блокера не пишет событий архивной задаче.
	b := mk(t, s, "блокер", func(n *NewTask) { n.Project = "infra" })
	if _, err := s.UnarchiveProject(ctx, "strict", "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(ctx, b, "blocks", arch, "test"); err != nil {
		t.Fatal(err)
	}
	s.ArchiveProject(ctx, "strict", true, "test")
	n0 := len(mustDetail(t, s, arch).Log)
	setStatus(t, s, b, "done")
	if n := len(mustDetail(t, s, arch).Log); n != n0 {
		t.Fatal("событие о блокере в архивной задаче")
	}
}

func mustDetail(t *testing.T, s *Store, id int64) *TaskDetail {
	t.Helper()
	d, err := s.Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLabelNamesUniqueIgnoringCase(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "ui", Name: ptr("Интерфейс"), Author: "t"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "ui2", Name: ptr("ИНТЕРФЕЙС"), Author: "t"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("имя другим регистром: %v", err)
	}
	if _, err := s.CreateLabel(ctx, LabelInput{Key: "web", Author: "t"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateLabel(ctx, "web", LabelInput{Name: ptr("интерфейс"), Author: "t"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("переименование в чужое имя: %v", err)
	}
}

func ptr(s string) *string { return &s }

func TestSameWorkflowSwitchNoAudit(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	std, _ := defaultWorkflowID(s.db)
	n0, _ := s.Audit(ctx, 100)
	if _, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: std, Author: "t"}); err != nil {
		t.Fatal(err)
	}
	if n1, _ := s.Audit(ctx, 100); len(n1) != len(n0) {
		t.Fatal("запись в журнале настроек при смене процесса на тот же")
	}
}

// ---------- старая схема: данные, которых CHECK не примут ----------

func TestMigrationPreflightFixesV1Data(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v1.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0].sql + `; PRAGMA user_version = 1;`); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("я", 300)
	ins := `INSERT INTO tasks(id, title, description, status, project, priority, refs, due, points, hours, value, rank, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,'2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')`
	mustExec(t, db, ins, 1, long, strings.Repeat("ж", 40000), "", "  ", 9, "", "31.12.2026", 4, -1.0, 7, "a0")
	mustExec(t, db, ins, 2, "   ", "", "todo", strings.Repeat("p", 70), 2, "", nil, 3, nil, nil, "b")
	mustExec(t, db, ins, 3, "норм", "", "todo", "ok", 2, "", nil, nil, nil, nil, "C!")
	mustExec(t, db, `INSERT INTO task_links(kind, src, dst, created_at) VALUES ('relates_to', 3, 1, 'x'), ('weird', 1, 2, 'x')`)
	mustExec(t, db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (1, 'note', '', 't', 'x')`)
	mustExec(t, db, `INSERT INTO task_tags(task_id, tag) VALUES (1, '  '), (2, ?), (3, 'ok')`, strings.Repeat("t", 80))
	db.Close()

	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция данных v1 с нарушениями: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	t1, _ := s.Get(ctx, 1)
	if len([]rune(t1.Title)) != 200 || t1.Status != "todo" || t1.Project != "" || t1.Priority != 2 || t1.Due != "" ||
		t1.Points != nil || t1.Hours != nil || t1.Value != nil || len(t1.Description) > 65536 {
		t.Fatalf("#1 после подготовки: %+v", t1)
	}
	t2, _ := s.Get(ctx, 2)
	if t2.Title != "(без заголовка)" || len(t2.Project) != 60 || len(t2.Tags) != 1 || len(t2.Tags[0]) != 60 {
		t.Fatalf("#2 после подготовки: %+v", t2)
	}
	d1, _ := s.Detail(ctx, 1)
	if len(d1.Relations.RelatesTo) != 1 || d1.Log[0].Author != "неизвестно" || d1.Log[0].Kind != "event" {
		t.Fatalf("связи и журнал #1: %+v", d1)
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "backups"))
	if len(ents) != 1 || !strings.HasPrefix(ents[0].Name(), "premigration-schema-v1-") {
		t.Fatalf("снимок перед миграцией схемы: %v", ents)
	}
	if got := countTasks(t, filepath.Join(dir, "backups", ents[0].Name())); got != 3 {
		t.Fatalf("в снимке %d задач", got)
	}
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
