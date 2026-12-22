//go:build pg && !ui

package web

// Сверка JQL, текстового поиска и отчётов на двух бэкендах: одни данные, одни часы,
// ответы — ключи задач в порядке выдачи — совпадают. Расхождение пишет оба ответа.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// parityStores — SQLite в памяти и свежая база Postgres на одних и тех же данных.
func parityStores(t *testing.T, seed func(*testing.T, *store.Store)) (lite, pg *store.Store) {
	t.Helper()
	var err error
	if lite, err = store.OpenStore(":memory:", 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	store.FreeStandardWorkflow(t, lite)
	t.Cleanup(func() { lite.Close() })
	store.Must(t, store.ErrOnly(lite.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"})))
	pg = store.NewTestStore(t)
	seed(t, lite)
	seed(t, pg)
	return lite, pg
}

// seedParity — три проекта, спринты, версии, метки, связи и заголовки, на которых порядок текста в
// локали и побайтовый расходятся (регистр, дефис, пробел, кириллица, ё).
func seedParity(t *testing.T, s *store.Store) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	step := func(d time.Duration) { now = now.Add(d) }
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "web", Name: store.Ptr("Веб-сайт"), Author: "test"})))
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "ops", Author: "test"})))
	for _, l := range []string{"ui", "api", "db"} {
		store.Must(t, store.ErrOnly(s.CreateLabel(ctx, store.LabelInput{Key: l, Author: "test"})))
	}
	v10, err := s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("1.0"), ReleaseDate: store.Ptr("2026-12-20"), Author: "test"})
	store.Must(t, err)
	v09, err := s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("0.9"), Author: "test"})
	store.Must(t, err)
	sp1 := store.MkSprint(t, s, "infra", "Спринт 1", 20)
	_, err = s.UpdateSprint(ctx, sp1.ID, store.SprintInput{StartDate: store.Ptr("2026-12-01"), EndDate: store.Ptr("2026-12-14"), Author: "test"})
	store.Must(t, err)
	store.MkSprint(t, s, "infra", "Спринт 2", 0)
	ids := map[string]int64{}
	add := func(key, title string, o ...func(*store.NewTask)) {
		step(5 * time.Hour)
		ids[key] = store.Mk(t, s, title, o...)
	}
	pr := func(p, typ, prio string) func(*store.NewTask) {
		return func(n *store.NewTask) { n.Project, n.Type, n.Priority = p, typ, prio }
	}
	add("a", "Падает вход", pr("infra", "bug", "P0"), func(n *store.NewTask) {
		n.Tags, n.Assignee, n.Points, n.Sprint, n.Due = []string{"ui"}, "владелец", store.PtrInt(3), "Спринт 1", "2026-12-05"
		n.Description = "После ВХОДА через Ёжика ничего не открывается"
	})
	add("b", "Вложения в задачах", pr("infra", "story", "P2"), func(n *store.NewTask) {
		n.Tags, n.Assignee, n.Points, n.FixVersion, n.Description = []string{"api", "ui"}, "claude-a", store.PtrInt(8), "1.0", "превью картинок"
		n.Due, n.Start = "2026-12-12", "2026-12-03"
	})
	add("c", "ёлка", pr("infra", "task", "P1"), func(n *store.NewTask) { n.Assignee, n.Points = "claudeb", store.PtrInt(2); n.Start = "2026-12-07" })
	add("d", "Ёжик", pr("infra", "task", "P3"), func(n *store.NewTask) { n.Assignee = "claude-b"; n.Tags = []string{"db"} })
	add("e", "арбуз", pr("web", "task", "P2"), func(n *store.NewTask) { n.Assignee, n.Due = "claude-a", "2026-12-05" })
	add("f", "Арбуз", pr("web", "bug", "P0"), func(n *store.NewTask) { n.Points, n.FixVersion = store.PtrInt(5), "" })
	add("g", "apple pie", pr("ops", "task", "P2"), func(n *store.NewTask) { n.Description = "50% скидка_и \\ слэш" })
	add("h", "Apple", pr("ops", "story", "P1"), func(n *store.NewTask) { n.Assignee, n.Tags = "Claude-c", []string{"api"} })
	add("i", "b-side", pr("ops", "task", "P2"), func(n *store.NewTask) { n.Due = "2026-11-30" })
	add("j", "b side", pr("ops", "task", "P2"), func(n *store.NewTask) { n.Description = "ЗАГЛАВНЫЕ БУКВЫ и Ю-ЮЮ" })
	add("k", "Без проекта", func(n *store.NewTask) { n.Priority = "P3" })
	add("l", "Старая готовая", pr("infra", "task", "P3"), store.WithStatus("done"))
	add("m", "Подзадача падения", func(n *store.NewTask) {
		n.Project, n.Type, n.Parent, n.Points = "infra", "subtask", ids["a"], store.PtrInt(1)
	})
	add("n", "Blocked", func(n *store.NewTask) {
		n.Project, n.BlockedBy, n.Priority, n.Assignee = "infra", []int64{ids["d"]}, "P1", "claude-a"
	})
	add("o", "Zebra", pr("web", "task", "P2"), func(n *store.NewTask) { n.Tags = []string{"ui", "api"} })
	add("p", "Эпик вложений", pr("infra", "epic", "P1"), func(n *store.NewTask) { n.Start, n.Due = "2026-12-02", "2026-12-25" })
	add("q", "Часть эпика", func(n *store.NewTask) {
		n.Project, n.Parent, n.Points, n.Start, n.Due = "infra", ids["p"], store.PtrInt(2), "2026-12-04", "2026-12-18"
	})
	add("r", "Другая часть", func(n *store.NewTask) { n.Project, n.Parent, n.Points = "infra", ids["p"], store.PtrInt(3) })
	add("s", "Выпущено в 0.9", pr("infra", "task", "P2"), func(n *store.NewTask) { n.FixVersion = "0.9" }, store.WithStatus("done"))
	add("t", "Запланировано", pr("infra", "task", "P2"), func(n *store.NewTask) { n.Sprint = "Спринт 2" })
	// Закрытый спринт с одной задачей.
	store.MkSprint(t, s, "infra", "Спринт 0", 0)
	add("z", "Из старого спринта", pr("infra", "task", "P2"), func(n *store.NewTask) { n.Sprint = "Спринт 0" })
	sp0 := store.MustVal(s.List(ctx, store.Filter{JQL: `sprint = "Спринт 0"`}))[0].SprintID
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, *sp0, store.SprintInput{Author: "test"})))
	store.SetStatus(t, s, ids["z"], "done")
	_, err = s.CompleteSprint(ctx, *sp0, store.CompleteInput{Author: "test"})
	store.Must(t, err)
	// Движение по времени: закрытая, перенесённая, снятая оценка.
	step(26 * time.Hour)
	store.SetStatus(t, s, ids["c"], "in_progress")
	step(30 * time.Hour)
	store.SetStatus(t, s, ids["e"], "done")
	store.SetStatus(t, s, ids["q"], "done")
	step(2 * time.Hour)
	_, err = s.Update(ctx, ids["b"], store.Patch{Sprint: store.Ptr("Спринт 1"), Author: "test"})
	store.Must(t, err)
	store.Must(t, store.ErrOnly(s.StartSprint(ctx, sp1.ID, store.SprintInput{Author: "test"})))
	step(24 * time.Hour)
	store.SetStatus(t, s, ids["a"], "done")
	step(22 * time.Hour)
	_, err = s.Update(ctx, ids["b"], store.Patch{Points: store.PtrInt(5), Author: "test"})
	store.Must(t, err)
	_, err = s.ReleaseVersion(ctx, v09.ID, store.ReleaseInput{Author: "test"})
	store.Must(t, err)
	_ = v10
	step(3 * time.Hour)
	ids["fresh"] = store.Mk(t, s, "Свежая задача", pr("web", "task", "P2")) // создана «сейчас»: относительные даты (-90m, -30h, startOfWeek) не пусты
}

func keysOf(t *testing.T, s *store.Store, jql string) string {
	t.Helper()
	res, err := s.Search(context.Background(), store.SearchInput{JQL: jql})
	if err != nil {
		return "ОШИБКА: " + err.Error()
	}
	var k []string
	for _, x := range res.Tasks {
		k = append(k, x.Handle())
	}
	return strings.Join(k, " ")
}

// TestJQLParityTable — по одному запросу на оператор, функцию и сортировку; ключи в порядке выдачи.
func TestJQLParityTable(t *testing.T) {
	lite, pg := parityStores(t, seedParity)
	queries := []string{
		// сравнения и перечисления
		"project = infra ORDER BY key",
		"project = WEB ORDER BY key",
		`project = "Веб-сайт" ORDER BY key`,
		"project != infra ORDER BY key",
		"project IS EMPTY ORDER BY key",
		"project IN (web, ops) ORDER BY key",
		"project NOT IN (web, ops) ORDER BY key",
		"type IN (bug, story) ORDER BY key",
		"type NOT IN (bug, story) ORDER BY key",
		"status = done ORDER BY key",
		`status = "In Progress" OR status = done ORDER BY key`,
		"status != done ORDER BY key",
		"category IN (active, done) ORDER BY key",
		"label = ui ORDER BY key",
		"label IN (ui, db) ORDER BY key",
		"label != api ORDER BY key",
		"label IS EMPTY ORDER BY key",
		"label IS NOT EMPTY ORDER BY key",
		"assignee = currentUser() ORDER BY key",
		"assignee IN (claude-a, claude-b, claudeb) ORDER BY key",
		"assignee != claude-a ORDER BY key",
		"assignee IS EMPTY ORDER BY key",
		"assignee IS NOT EMPTY ORDER BY key",
		"priority = P0 ORDER BY key",
		"priority > P2 ORDER BY key",
		"priority <= P1 ORDER BY key",
		"priority IN (P0, P3) ORDER BY key",
		"sprint IN openSprints() ORDER BY key",
		"sprint IN futureSprints() ORDER BY key",
		"sprint IN closedSprints() ORDER BY key",
		`sprint = "Спринт 1" ORDER BY key`,
		"sprint IS EMPTY ORDER BY key",
		"fixVersion = 1.0 ORDER BY key",
		"fixVersion IN unreleasedVersions() ORDER BY key",
		"fixVersion IN releasedVersions() ORDER BY key",
		"fixVersion IS EMPTY ORDER BY key",
		"estimate >= 5 ORDER BY key",
		"estimate != 3 ORDER BY key",
		"estimate IS EMPTY ORDER BY key",
		"key = INF-1 ORDER BY key",
		"key IN (inf-002, 4, NOPE-9) ORDER BY key",
		"parent = INF-1 ORDER BY key",
		"parent IS EMPTY ORDER BY key",
		"blocked = true ORDER BY key",
		"blocked = false AND project = infra ORDER BY key",
		// даты: абсолютные, относительные, функции
		"created >= 2026-12-02 ORDER BY key",
		"created < 2026-12-02 ORDER BY key",
		"created = 2026-12-02 ORDER BY key",
		"created != 2026-12-02 ORDER BY key",
		"created > 2026-12-02 ORDER BY key",
		"created <= 2026-12-02 ORDER BY key",
		`created >= "2026-12-02 03:00" ORDER BY key`,
		"created >= -3d ORDER BY key",
		"created >= -2w ORDER BY key",
		"created >= -30h ORDER BY key",
		"updated >= -90m ORDER BY key",
		"updated >= startOfDay() ORDER BY key",
		"created >= startOfWeek() ORDER BY key",
		"created >= startOfMonth() ORDER BY key",
		"updated <= now() ORDER BY key",
		"resolved IS NOT EMPTY ORDER BY resolved",
		"resolved IS EMPTY AND project = infra ORDER BY key",
		"resolved >= -2d ORDER BY key",
		"due < 2026-12-06 ORDER BY key",
		"due >= 2026-12-05 ORDER BY due, key",
		"due != 2026-12-05 ORDER BY key",
		"due IS EMPTY ORDER BY key",
		"due <= startOfDay() ORDER BY key",
		"start >= -5d ORDER BY key",
		"start IS NOT EMPTY ORDER BY key",
		// булева логика
		"NOT (type = bug OR project = web) ORDER BY key",
		"type = task OR type = bug AND priority = P0 ORDER BY key",
		"(type = task OR type = bug) AND priority = P0 ORDER BY key",
		// текст: регистр, кириллица, метасимволы LIKE
		`text ~ "вход" ORDER BY key`,
		`text ~ "ВХОДА" ORDER BY key`,
		`text ~ "ёжик" ORDER BY key`,
		`text ~ "ЁЖИК" ORDER BY key`,
		`text ~ "арбуз" ORDER BY key`,
		`text !~ "арбуз" ORDER BY key`,
		`title ~ "Вложения" ORDER BY key`,
		`title ~ "ЁЛ" ORDER BY key`,
		`title !~ "ё" ORDER BY key`,
		`summary ~ "APPLE" ORDER BY key`,
		`description ~ "ЗАГЛАВНЫЕ" ORDER BY key`,
		`description ~ "ю-юю" ORDER BY key`,
		`description !~ "превью" ORDER BY key`,
		`text ~ "50%" ORDER BY key`,
		`text ~ "а_и" ORDER BY key`,
		`text ~ "аби" ORDER BY key`, // «_» в запросе не шаблон: пусто
		`text ~ "\\" ORDER BY key`,
		`text ~ "%" ORDER BY key`,
		`text ~ "_" ORDER BY key`,
		`text ~ "b" ORDER BY key`,
		`text ~ "b-s" ORDER BY key`,
		`title ~ "x' OR 1=1 --" ORDER BY key`,
		// сортировки: текст побайтово, NULL в конце при любом направлении
		"ORDER BY title",
		"ORDER BY title DESC",
		"ORDER BY summary, key DESC",
		"ORDER BY assignee, key",
		"ORDER BY assignee DESC, key",
		"ORDER BY project, title",
		"ORDER BY project DESC, key",
		"ORDER BY type, priority, key",
		"ORDER BY category, key",
		"ORDER BY status, key",
		"ORDER BY priority, updated DESC",
		"ORDER BY due",
		"ORDER BY due DESC",
		"ORDER BY start",
		"ORDER BY start DESC",
		"ORDER BY estimate",
		"ORDER BY estimate DESC, key",
		"ORDER BY resolved",
		"ORDER BY resolved DESC",
		"ORDER BY created DESC",
		"ORDER BY updated",
		"ORDER BY rank",
		"ORDER BY key DESC",
		"project = infra AND status != done ORDER BY due, priority, created DESC",
		// ошибки одинаковы
		"nofield = 1",
		"created >= вчера",
		"priority ~ x",
	}
	// Запросы, у которых пустой ответ задуман (на обоих бэкендах): остальные обязаны что-то находить.
	wantEmpty := map[string]bool{
		`text ~ "аби" ORDER BY key`:           true, // «_» и «%» экранируются, а не работают шаблоном
		`title ~ "x' OR 1=1 --" ORDER BY key`: true, // значение — параметр, не SQL
		"project IS EMPTY ORDER BY key":       true, // задачи без проекта не бывает
	}
	errQuery := map[string]bool{"nofield = 1": true, "created >= вчера": true, "priority ~ x": true}
	if len(queries) < 25 {
		t.Fatal("мало запросов")
	}
	empty := 0
	for _, q := range queries {
		a, b := keysOf(t, lite, q), keysOf(t, pg, q)
		if a != b {
			t.Errorf("запрос %q:\nsqlite:   %s\npostgres: %s", q, a, b)
		}
		if a == "" {
			empty++
			if !wantEmpty[q] {
				t.Errorf("запрос %q: пустой ответ, а таблица этого не обещает — сверка вхолостую", q)
			}
		} else if wantEmpty[q] {
			t.Errorf("запрос %q: ждали пустой ответ, получили %s", q, a)
		}
		if strings.HasPrefix(a, "ОШИБКА") != errQuery[q] {
			t.Errorf("запрос %q: ошибка там, где не ждали (или нет там, где ждали): %s", q, a)
		}
	}
	t.Logf("запросов: %d, с пустым ответом: %d", len(queries), empty)
}

// TestPGParityReports — burndown, cumulative flow, velocity, версии, роадмап, статус и дашборд на одном
// сценарии и одних часах: JSON ответов совпадает побайтно.
func TestPGParityReports(t *testing.T) {
	lite, pg := parityStores(t, seedParity)
	ctx := context.Background()
	reports := map[string]func(*store.Store) (any, error){
		"burndown-1": func(s *store.Store) (any, error) { return s.Burndown(ctx, 1) },
		"flow-30":    func(s *store.Store) (any, error) { return service.New(s).Reports().Flow(ctx, "", 30, "tasks") },
		"flow-pts":   func(s *store.Store) (any, error) { return service.New(s).Reports().Flow(ctx, "", 14, "points") },
		"flow-infra": func(s *store.Store) (any, error) { return service.New(s).Reports().Flow(ctx, "infra", 10, "tasks") },
		"flow-web":   func(s *store.Store) (any, error) { return service.New(s).Reports().Flow(ctx, "web", 10, "points") },
		"velocity":   func(s *store.Store) (any, error) { return service.New(s).Reports().Velocity(ctx, 8) },
		"releases":   func(s *store.Store) (any, error) { return service.New(s).Reports().Releases(ctx, "infra") },
		"roadmap":    func(s *store.Store) (any, error) { return service.New(s).Reports().Roadmap(ctx, "infra", true) },
		"status":     func(s *store.Store) (any, error) { return service.New(s).Reports().Status(ctx, "", "") },
		"dashboard":  func(s *store.Store) (any, error) { return service.New(s).Reports().Dashboard(ctx, store.Owner()) },
		"assignees":  func(s *store.Store) (any, error) { return s.Assignees(ctx) },
	}
	for name, f := range reports {
		a, errA := f(lite)
		b, errB := f(pg)
		if (errA == nil) != (errB == nil) {
			t.Errorf("%s: ошибки расходятся: sqlite=%v postgres=%v", name, errA, errB)
			continue
		}
		ja, _ := json.Marshal(a)
		jb, _ := json.Marshal(b)
		if string(ja) != string(jb) {
			t.Errorf("%s расходится:\nsqlite:   %s\npostgres: %s", name, ja, jb)
		}
		if len(ja) < 5 {
			t.Errorf("%s: пустой ответ %s", name, ja)
		}
	}
}

// TestPGSearchTrigram — на Postgres подстрока ищется по GIN pg_trgm, а не последовательным чтением, и
// кириллица понижается в базе с любой локалью.
func TestPGSearchTrigram(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	for i := 0; i < 300; i++ { // планировщик выберет индекс только на таблице не из нескольких строк
		store.Mk(t, s, fmt.Sprintf("Задача %d про вложения и превью", i), func(n *store.NewTask) { n.Project = "infra" })
	}
	store.Mk(t, s, "Редкое слово ЩЕГОЛ в заголовке", func(n *store.NewTask) { n.Project = "infra"; n.Description = "ЁЖИКОВЫЙ хвост" })
	for _, c := range []struct{ col, v string }{{"t.search", "щегол"}, {"ulower(t.title)", "щегол"}, {"ulower(t.description)", "ёжиков"}} {
		cond, args := store.TextMatch(c.col, c.v)
		plan := explainPG(t, s, `SELECT t.id FROM tasks t WHERE `+cond, args...)
		if !strings.Contains(plan, "Bitmap Index Scan") || !strings.Contains(plan, "_trgm") {
			t.Errorf("%s: поиск идёт мимо GIN:\n%s", c.col, plan)
		}
	}
	res, err := s.Search(ctx, store.SearchInput{JQL: `title ~ "ЩЕГОЛ" AND description ~ "Ёжиков"`})
	store.Must(t, err)
	if res.Count != 1 {
		t.Errorf("поиск по кириллице: %d задач, нужна одна", res.Count)
	}
}

// explainPG — план запроса с отключённым последовательным чтением: на маленькой таблице оценка
// стоимости всё равно предпочла бы его, а проверяем, что индекс подходит оператору.
func explainPG(t *testing.T, s *store.Store, q string, args ...any) string {
	t.Helper()
	conn, err := s.DB.Conn(context.Background())
	store.Must(t, err)
	defer conn.Close()
	_, err = conn.ExecContext(context.Background(), `SET enable_seqscan = off`)
	store.Must(t, err)
	rows, err := conn.QueryContext(context.Background(), `EXPLAIN `+q, args...)
	store.Must(t, err)
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var l string
		store.Must(t, rows.Scan(&l))
		b.WriteString(l + "\n")
	}
	return b.String()
}

// pgCtypeProbe — база с заданной локалью: миграции накатываются, возвращается Store и сведения о
// кириллице: что делает lower() базы, что отвечает ulower, сколько триграмм у «Жук» и ходит ли поиск в GIN.
type ctypeProbe struct {
	plainLower, ulower string
	trigrams           int
	usesGIN            bool
}

func probeDatabase(t *testing.T, with string) ctypeProbe {
	t.Helper()
	raw := store.PgAdminURL(t)
	_, admin, err := store.PgTemplate(raw)
	store.Must(t, err)
	name := store.PgRandName("tb_c_")
	if _, err := admin.Exec(`CREATE DATABASE ` + name + ` TEMPLATE template0 ENCODING 'UTF8' ` + with); err != nil {
		t.Skipf("база (%s) не создаётся: %v", with, err)
	}
	t.Cleanup(func() { admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`) })
	url := store.PgDBURL(raw, name)
	store.Must(t, store.MigratePG(context.Background(), url))
	st, err := store.OpenPG(url, time.Hour)
	store.Must(t, err)
	defer st.Close()
	var p ctypeProbe
	store.Must(t, st.DB.QueryRow(`SELECT lower('ЖУК')`).Scan(&p.plainLower))
	store.Must(t, st.DB.QueryRow(`SELECT ulower('ЖУК Ёё Zz')`).Scan(&p.ulower))
	store.Must(t, st.DB.QueryRow(`SELECT cardinality(show_trgm('Жук'))`).Scan(&p.trigrams))
	store.Must(t, store.ErrOnly(st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"})))
	for i := 0; i < 300; i++ {
		store.Mk(t, st, fmt.Sprintf("Задача %d про вложения", i), func(n *store.NewTask) { n.Project = "infra" })
	}
	cond, args := store.TextMatch("t.search", "вложен")
	p.usesGIN = strings.Contains(explainPG(t, st, `SELECT t.id FROM tasks t WHERE `+cond, args...), "_trgm")
	return p
}

// TestPGCyrillicByDatabaseLocale — что даёт локаль базы: ulower понижает кириллицу в любой, а
// pg_trgm при LC_CTYPE C триграмм из кириллицы не строит (GIN бесполезен, ответ верный).
// Поэтому нужна UTF-8 ctype, а OpenPG предупреждает в лог (pgTextCheck).
func TestPGCyrillicByDatabaseLocale(t *testing.T) {
	// Как кластер в compose.yaml / pg-test.sh: UTF-8, провайдер ICU, ctype контейнера.
	good := probeDatabase(t, `LOCALE_PROVIDER icu ICU_LOCALE 'und'`)
	if good.ulower != "жук ёё zz" || good.trigrams == 0 || !good.usesGIN {
		t.Errorf("база как в compose: %+v — нужны ulower по-русски, триграммы кириллицы и GIN", good)
	}
	// ICU-провайдер, но ctype C: lower() (ICU) кириллицу понижает, а триграммы pg_trgm берёт из ctype.
	ic := probeDatabase(t, `LOCALE_PROVIDER icu ICU_LOCALE 'und' LC_COLLATE 'C' LC_CTYPE 'C'`)
	if ic.ulower != "жук ёё zz" || ic.trigrams != 0 {
		t.Errorf("ICU + ctype C: %+v — ждали работающий ulower и ноль триграмм кириллицы", ic)
	}
	// Для сравнения — libc C/C: ICU-ветка миграции исполняется, но индексу кириллица недоступна.
	c := probeDatabase(t, `LOCALE_PROVIDER libc LC_COLLATE 'C' LC_CTYPE 'C'`)
	if c.plainLower != "ЖУК" {
		t.Errorf("lower() в базе C понизил кириллицу (%q): ICU-ветка миграции не исполнялась, тест ничего не проверяет", c.plainLower)
	}
	if c.ulower != "жук ёё zz" {
		t.Errorf("ulower в базе C = %q", c.ulower)
	}
	t.Logf("база C/C: триграмм у «Жук» %d, поиск ходит в GIN: %v", c.trigrams, c.usesGIN)
	if c.trigrams != 0 {
		t.Errorf("в базе C/C у «Жук» %d триграмм: комментарий миграции и README (ctype C — без индекса для не-ASCII) устарели", c.trigrams)
	}
}

// TestPGMigrateAsDatabaseOwner — миграции (в том числе CREATE EXTENSION pg_trgm) проходят под
// ролью-владельцем базы без суперпользователя; нужны только LOGIN и CREATEROLE.
func TestPGMigrateAsDatabaseOwner(t *testing.T) {
	raw := store.PgAdminURL(t)
	_, admin, err := store.PgTemplate(raw)
	store.Must(t, err)
	role, db := store.PgRandName("tb_own_"), store.PgRandName("tb_o_")
	if _, err := admin.Exec(`CREATE ROLE ` + role + ` LOGIN CREATEROLE PASSWORD 'own-` + role + `'`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(`CREATE DATABASE ` + db + ` OWNER ` + role); err != nil {
		admin.Exec(`DROP ROLE ` + role)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec(`DROP DATABASE ` + db + ` WITH (FORCE)`)
		admin.Exec(`DROP OWNED BY ` + role)
		admin.Exec(`DROP ROLE ` + role)
	})
	u, err := url.Parse(store.PgDBURL(raw, db))
	store.Must(t, err)
	u.User = url.UserPassword(role, "own-"+role)
	if err := store.MigratePG(context.Background(), u.String()); err != nil {
		t.Fatalf("миграции под владельцем базы без суперправ: %v", err)
	}
	var super bool
	store.Must(t, admin.QueryRow(`SELECT rolsuper FROM pg_roles WHERE rolname = $1`, role).Scan(&super))
	if super {
		t.Fatal("роль оказалась суперпользователем: тест ничего не доказывает")
	}
}

// условия dor/dod на двух бэкендах — ключи в порядке выдачи совпадают.
func TestJQLChecklistParity(t *testing.T) {
	lite, pg := parityStores(t, func(t *testing.T, s *store.Store) { seedChecklistJQL(t, s) })
	for _, c := range checklistJQLCases {
		q := c.jql + " ORDER BY key"
		if a, b := keysOf(t, lite, q), keysOf(t, pg, q); a != b || strings.HasPrefix(a, "ОШИБКА") {
			t.Errorf("%s: sqlite %q, postgres %q", c.jql, a, b)
		}
	}
}
