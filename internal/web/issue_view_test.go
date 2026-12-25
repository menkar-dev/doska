package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Картинки вложений в описании (вставка из буфера): только путь
// вложения, подпись экранирована, чужой адрес картинкой не становится.
func TestMarkdownAttachmentImage(t *testing.T) {
	out := string(renderMarkdown(`см. ![shot.png](/api/attachments/12/raw) и дальше`))
	want := `<a href="/api/attachments/12/raw" target="_blank" rel="noopener"><img src="/api/attachments/12/raw" alt="shot.png" loading="lazy"></a>`
	if !strings.Contains(out, want) {
		t.Fatalf("картинка вложения: %s", out)
	}
	for _, in := range []string{
		`![x](https://evil/a.png)`,
		`![x](/api/attachments/1/raw?x=1)`,
		`![x](/api/attachments/../../login/raw)`,
		`![x](javascript:alert(1))`,
	} {
		if out := string(renderMarkdown(in)); strings.Contains(out, "<img") {
			t.Errorf("%q → картинка: %s", in, out)
		}
	}
	out = string(renderMarkdown(`![a" onerror="alert(1)<b>](/api/attachments/3/raw)`))
	if strings.Contains(out, `" onerror=`) || strings.Contains(out, "<b>") || !strings.Contains(out, `alt="a&#34; onerror=&#34;alert(1)&lt;b&gt;"`) {
		t.Fatalf("подпись не экранирована: %s", out)
	}
}

func TestIssueFormats(t *testing.T) {
	for in, want := range map[string]string{"claude-design": "CD", "owner": "OW", "владелец": "ВЛ", "qa_bot": "QB", "": "?", "x": "X"} {
		if got := initials(in); got != want {
			t.Errorf("initials(%q) = %q, ждали %q", in, got, want)
		}
	}
	fn := langFuncs(i18n.LangEN, nil)
	durEn, agoEn := fn["durEn"].(func(int) string), fn["agoEn"].(func(string) string)
	dateEn, sizeEn := fn["dateEn"].(func(string) string), fn["sizeEn"].(func(int64) string)
	for in, want := range map[int]string{0: "0m", 45: "45m", 60: "1h", 130: "2h 10m"} {
		if got := durEn(in); got != want {
			t.Errorf("durEn(%d) = %q", in, got)
		}
	}
	now := time.Now().UTC()
	for d, want := range map[time.Duration]string{10 * time.Second: "just now", 4 * time.Minute: "4 min ago",
		3 * time.Hour: "3 hours ago", 30 * time.Hour: "yesterday", 72 * time.Hour: "3 days ago"} {
		if got := agoEn(now.Add(-d).Format(store.TimeLayout)); got != want {
			t.Errorf("agoEn(-%v) = %q, ждали %q", d, got, want)
		}
	}
	if dateEn("2026-12-04") != "Dec 4, 2026" || sizeEn(212*1024) != "212 KB" || fileKind("a.PNG", "") != "png" || fileKind("x", "image/webp") != "webp" {
		t.Fatal("даты, размеры, виды файлов")
	}
	if !strings.Contains(string(avatar(i18n.LangEN, "claude-a", true)), `class="yt-ava lg agent"`) || strings.Contains(string(avatar(i18n.LangEN, store.Owner(), false)), "agent") {
		t.Fatal("аватар: агент — квадратом, владелец — кругом")
	}
}

// Страница задачи: панель полей с выбором на месте, разрешённые переходы,
// спринты по порядку без закрытых, исходный текст для правки на месте
// экранирован, архивный проект — без правки.
func TestIssuePageFieldsPanel(t *testing.T) {
	srv, s, _ := flowServer(t)
	ctx := context.Background()
	id := store.Mk(t, s, "строгая <script>x</script>", store.InStrict, func(n *store.NewTask) {
		n.Description = "**жирный** и <img src=x onerror=alert(1)>"
	})
	store.SetStatus(t, s, id, "doing")
	// Спринты: закрытый, идущий, запланированный без даты и с датой.
	closed, err := s.CreateSprint(ctx, store.SprintInput{Name: store.Ptr("Старый"), Author: "test"})
	store.Must(t, err)
	_, err = s.StartSprint(ctx, closed.ID, store.SprintInput{Author: "test"})
	store.Must(t, err)
	_, err = s.CompleteSprint(ctx, closed.ID, store.CompleteInput{MoveTo: "backlog", Author: "test"})
	store.Must(t, err)
	active, err := s.CreateSprint(ctx, store.SprintInput{Name: store.Ptr("Идущий"), Author: "test"})
	store.Must(t, err)
	_, err = s.StartSprint(ctx, active.ID, store.SprintInput{Author: "test"})
	store.Must(t, err)
	store.Must(t, store.ErrOnly(s.CreateSprint(ctx, store.SprintInput{Name: store.Ptr("Без даты"), Author: "test"})))
	store.Must(t, store.ErrOnly(s.CreateSprint(ctx, store.SprintInput{Name: store.Ptr("Поздний"), StartDate: store.Ptr("2030-02-01"), Author: "test"})))
	store.Must(t, store.ErrOnly(s.CreateSprint(ctx, store.SprintInput{Name: store.Ptr("Ранний"), StartDate: store.Ptr("2030-01-01"), Author: "test"})))

	page := string(call(t, srv, "GET", "/browse/"+store.Itoa(id), nil, 200))
	for _, want := range []string{
		`data-inline="title"`, `data-inline="description"`, `<template data-raw="description">**жирный** и &lt;img src=x onerror=alert(1)&gt;</template>`,
		`data-field="status" data-kind="list"`, `data-field="sprint" data-kind="list" data-search`, `data-field="tags" data-kind="multi"`,
		`data-field="estimate_hours" data-kind="input"`, `data-form="worklog"`, `/static/issue.js`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("страница задачи: нет %q", want)
		}
	}
	if strings.Contains(page, "<script>x</script>") || strings.Contains(page, "<img src=x") {
		t.Fatal("страница задачи: текст задачи не экранирован")
	}
	sp := page[strings.Index(page, `data-field="sprint"`):]
	sp = sp[:strings.Index(sp, `data-field="fix_version"`)]
	order := []string{"Идущий", "Ранний", "Поздний", "Без даты"}
	last := -1
	for _, n := range order {
		i := strings.Index(sp, `data-label="`+n+`"`)
		if i < 0 || i < last {
			t.Fatalf("спринты не по порядку %v: %s", order, sp)
		}
		last = i
	}
	if strings.Contains(sp, "Старый") || !strings.Contains(sp, `<div class="grp">Active</div>`) || !strings.Contains(sp, `<div class="grp">Planned</div>`) {
		t.Fatalf("закрытый спринт в выборе или нет групп: %s", sp)
	}

	// Архивный проект: значения видны, правки на месте нет.
	store.Must(t, store.ErrOnly(s.CompleteSprint(ctx, active.ID, store.CompleteInput{MoveTo: "backlog", Author: "test"})))
	store.Must(t, store.ErrOnly(s.ArchiveProject(ctx, "strict", true, "test")))
	page = string(call(t, srv, "GET", "/browse/"+store.Itoa(id), nil, 200))
	page, _, _ = strings.Cut(page, "</main>") // ниже — общий диалог новой задачи
	if strings.Contains(page, "data-inline=") || strings.Contains(page, `aria-haspopup`) || strings.Contains(page, "<template data-raw") ||
		!strings.Contains(page, "data-readonly") || !strings.Contains(page, `data-field="status"`) {
		t.Fatal("архивная задача: правка на месте не должна предлагаться")
	}
}

// Кандидаты в родители: задаче — открытые эпики проекта, подзадаче — задачи,
// эпику — никого.
func TestIssueParentCandidates(t *testing.T) {
	srv := newTestServer(t)
	mkT := func(body map[string]any) int64 {
		var task service.TaskDTO
		store.Must(t, json.Unmarshal(call(t, srv, "POST", "/api/tasks", body, 201), &task))
		return task.ID
	}
	epic := mkT(map[string]any{"title": "Эпик", "project": "infra", "type": "epic"})
	mkT(map[string]any{"title": "Чужой эпик"})
	task := mkT(map[string]any{"title": "Задача", "project": "infra"})
	sub := mkT(map[string]any{"title": "Подзадача", "project": "infra", "type": "subtask"})
	cand := func(id int64) string {
		p := string(call(t, srv, "GET", "/browse/"+store.Itoa(id), nil, 200))
		p = p[strings.Index(p, `data-field="parent"`):]
		return p[:strings.Index(p, `data-field="estimate"`)]
	}
	if c := cand(task); !strings.Contains(c, "Эпик") || strings.Contains(c, "Чужой") || strings.Contains(c, ">Задача<") {
		t.Fatalf("родители задачи: %s", c)
	}
	if c := cand(sub); !strings.Contains(c, "Задача") || strings.Contains(c, ">Эпик<") {
		t.Fatalf("родители подзадачи: %s", c)
	}
	if c := cand(epic); strings.Contains(c, "<template>") {
		t.Fatalf("у эпика выбора родителя быть не должно: %s", c)
	}
}

// лента активности — события одной правки складываются, поля по-английски,
// составное событие спринта со статусом разбирается на два поля, «Списано» — во
// вкладке Time записью журнала работ, а не в истории.
func TestIssueActivity(t *testing.T) {
	// Разбор событий журнала.
	got := store.ParseEvent("Спринт: — → Sprint 4, Статус: Backlog → To Do")
	if len(got) != 2 || got[0].Field != "Sprint" || got[0].From != "—" || got[0].To != "Sprint 4" ||
		got[1].Field != "State" || got[1].From != "Backlog" || got[1].To != "To Do" {
		t.Fatalf("составное событие: %+v", got)
	}
	if got := store.ParseEvent("Статус: To Do → Blocked (ждём ревью)"); got[0].To != "Blocked" || got[0].Note != "ждём ревью" {
		t.Fatalf("причина: %+v", got)
	}
	if got := store.ParseEvent("Заголовок: a, Статус: b → c"); len(got) != 1 || got[0].Field != "Summary" || got[0].From != "a, Статус: b" {
		t.Fatalf("заголовок с «, Статус: » внутри режется: %+v", got)
	}
	if got := store.ParseEvent("Описание — изменено. Прежний текст:\nстарое\nвторая"); got[0].Field != "Description" || got[0].Old != "старое\nвторая" {
		t.Fatalf("описание: %+v", got)
	}
	if got := store.ParseEvent("Ссылки — добавлено"); got[0].Field != "References" || !got[0].Added {
		t.Fatalf("ссылки: %+v", got)
	}
	if got := store.ParseEvent("Связь: блокирует #3"); got[0].Text == "" {
		t.Fatalf("незнакомое событие — как есть: %+v", got)
	}

	srv, s, _ := flowServer(t)
	ctx := context.Background()
	id := store.Mk(t, s, "лента", store.InStrict)
	// Одна правка, два поля — одна запись «2 changes».
	call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"title": "Лента", "priority": "P0", "author": "claude-a"}, 200)
	store.Must(t, store.ErrOnly(s.Comment(ctx, id, "owner", "Первый **комментарий**")))
	store.Must(t, store.ErrOnly(s.LogWork(ctx, id, store.LogWorkInput{Time: "1h 30m", Comment: "разбор", Author: "claude-a"})))
	call(t, srv, "PATCH", "/api/tasks/"+store.Itoa(id), map[string]any{"description": "новое", "author": "owner"}, 200)

	d, err := s.Detail(ctx, id)
	store.Must(t, err)
	a := store.BuildActivity(d.Log, d.Worklog)
	if a.Comments != 1 || a.Times != 1 {
		t.Fatalf("счётчики: %d комментариев, %d времени", a.Comments, a.Times)
	}
	var kinds []string
	var two *store.ActItem
	for i, it := range a.Items {
		kinds = append(kinds, it.Kind)
		for _, c := range it.Changes {
			if strings.HasPrefix(c.Text, "Списано") {
				t.Fatalf("«Списано» попало в историю: %+v", it)
			}
		}
		if it.Kind == "history" && it.Author == "claude-a" {
			two = &a.Items[i]
		}
		if i > 0 && it.At < a.Items[i-1].At {
			t.Fatalf("лента не по времени: %v", kinds)
		}
	}
	if two == nil || len(two.Changes) != 2 || two.Changes[0].Field != "Summary" || two.Changes[1].Field != "Priority" {
		t.Fatalf("правка двух полей одной записью: %+v", two)
	}

	page := string(call(t, srv, "GET", "/browse/"+store.Itoa(id), nil, 200))
	for _, want := range []string{
		`data-activity data-show="all" data-order="oldest"`, `Comments <span>1</span>`, `Time <span>1</span>`,
		`<span>2 changes</span>`, `<span class="f">Summary:</span>`, `<span class="f">Description</span> added`,
		`data-act="time"`, `logged <b class="spent">1h 30m</b>`, `data-reply=`, `data-form="comment"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("лента на странице: нет %q", want)
		}
	}
	// Порядок журнала на странице — по времени (переворота больше нет): комментарий раньше описания.
	if strings.Index(page, "Первый <strong>комментарий</strong>") > strings.Index(page, `<span class="f">Description</span>`) {
		t.Fatalf("лента на странице не по возрастанию времени")
	}
}
