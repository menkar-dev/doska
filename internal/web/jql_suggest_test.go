package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// sg — подсказка к запросу, где «|» — курсор.
func sg(t *testing.T, s *store.Store, q string) *jql.Suggestion {
	t.Helper()
	rs := []rune(q)
	pos := -1
	for i, r := range rs {
		if r == '|' {
			pos = i
			rs = append(rs[:i], rs[i+1:]...)
			break
		}
	}
	res, err := jql.JQLSuggest(context.Background(), s, string(rs), pos)
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	return res
}

func texts(r *jql.Suggestion) []string {
	out := []string{}
	for _, it := range r.Items {
		out = append(out, it.Text)
	}
	return out
}

func find(r *jql.Suggestion, text string) *jql.SuggestItem {
	for i := range r.Items {
		if r.Items[i].Text == text {
			return &r.Items[i]
		}
	}
	return nil
}

func wantTexts(t *testing.T, q string, r *jql.Suggestion, ctx string, texts_ ...string) {
	t.Helper()
	if r.Context != ctx {
		t.Errorf("%q: контекст %q, ждали %q (%v)", q, r.Context, ctx, texts(r))
	}
	for _, w := range texts_ {
		if find(r, w) == nil {
			t.Errorf("%q: нет %q среди %v", q, w, texts(r))
		}
	}
}

func TestSuggestContexts(t *testing.T) {
	s, _ := jqlStore(t)
	cases := []struct {
		q    string
		ctx  string
		want []string
		not  []string
	}{
		{"|", "field", []string{"project", "status", "assignee"}, nil},
		{"sta|", "field", []string{"status"}, []string{"project"}},
		{"status |", "operator", []string{"=", "!=", "IN", "NOT IN"}, []string{"IS EMPTY", "~"}},
		{"assignee |", "operator", []string{"=", "IN", "IS EMPTY", "IS NOT EMPTY"}, []string{"~", ">"}},
		{"title |", "operator", []string{"~", "!~"}, []string{"="}},
		{"created |", "operator", []string{">=", "<", "="}, []string{"IN", "IS EMPTY"}},
		{"resolved |", "operator", []string{">=", "IS EMPTY"}, []string{"IN"}},
		{"estimate |", "operator", []string{">", "IS NOT EMPTY"}, []string{"~"}},
		{"priority |", "operator", []string{"=", "IN", ">"}, []string{"IS EMPTY"}},
		{"blocked |", "operator", []string{"=", "!="}, []string{"IN"}},
		{"nosuchfield |", "none", nil, nil},
		{"status NOT |", "keyword", []string{"IN"}, nil},
		{"assignee IS |", "keyword", []string{"EMPTY", "NOT EMPTY"}, nil},
		{"assignee IS NOT |", "keyword", []string{"EMPTY"}, []string{"NOT EMPTY"}},
		{"is: |", "value", []string{"blocked"}, nil},
		{"status IN |", "value", []string{"("}, nil},
		{"sprint IN |", "value", []string{"(", "openSprints()", "futureSprints()", "closedSprints()"}, nil},
		{"status = done |", "keyword", []string{"AND", "OR", "ORDER BY"}, []string{")"}},
		{"(status = done |", "keyword", []string{"AND", "OR", ")"}, nil},
		{"status = done AND |", "field", []string{"project", "type"}, nil},
		{"status = done OR NOT |", "field", []string{"project"}, nil},
		{"(status = done OR |", "field", []string{"label"}, nil},
		{"status IN (done |", "keyword", []string{",", ")"}, nil},
		{`status IN ("Done", |`, "value", []string{"Done"}, nil},
		{"sprint IN openSprints() |", "keyword", []string{"AND", "ORDER BY"}, nil},
		{"assignee = currentUser() |", "keyword", []string{"AND"}, nil},
		{"is: blocked |", "keyword", []string{"AND"}, nil},
		{"is:blocked |", "keyword", []string{"AND"}, nil},
		{"status = done ORDER |", "order", []string{"BY"}, nil},
		{"status = done ORDER BY |", "order", []string{"rank", "priority", "updated"}, nil},
		{"ORDER BY priority |", "order", []string{"ASC", "DESC", ","}, nil},
		{"ORDER BY priority DESC |", "order", []string{","}, nil},
		{"ORDER BY priority, |", "order", []string{"rank"}, nil},
		{"ORDER BY priority DESC, upd|", "order", []string{"updated"}, []string{"rank"}},
		{"title ~ |", "value", nil, nil},
		{"blocked = |", "value", []string{"true", "false"}, nil},
		{"created >= |", "value", []string{"now()", "startOfDay()", "-7d"}, nil},
		{"due < |", "value", []string{"startOfWeek()"}, nil},
	}
	for _, c := range cases {
		r := sg(t, s, c.q)
		wantTexts(t, c.q, r, c.ctx, c.want...)
		for _, n := range c.not {
			if find(r, n) != nil {
				t.Errorf("%q: лишнее %q", c.q, n)
			}
		}
		if len(r.Items) > jql.SuggestMax {
			t.Errorf("%q: %d вариантов, больше %d", c.q, len(r.Items), jql.SuggestMax)
		}
	}
}

func TestSuggestStatusValues(t *testing.T) {
	s, _ := jqlStore(t)
	r := sg(t, s, "status = |")
	wantTexts(t, "status = |", r, "value", "Done", "Backlog", "In Progress")
	done := find(r, "Done")
	if done == nil || done.Category != "done" || done.Count == nil || *done.Count != 1 || done.Kind != "value" {
		t.Fatalf("статус «Done»: %+v", done)
	}
	if done.Insert != "Done " {
		t.Errorf("вставка статуса: %q", done.Insert)
	}
	multi := find(r, "In Progress")
	if multi == nil || multi.Insert != `"In Progress" ` || multi.Category != "active" {
		t.Errorf("статус с пробелом без кавычек: %+v", multi)
	}
	// Последний — «category = active» вместо перечисления, от начала условия.
	last := r.Items[len(r.Items)-1]
	if last.Kind != "shortcut" || last.Text != "category = active" || last.From != 0 || last.To != len("status = ") {
		t.Errorf("последний пункт: %+v", last)
	}
	// Счётчик у статуса без задач — 0, а не пропуск.
	for _, it := range r.Items {
		if it.Kind == "value" && it.Count == nil {
			t.Errorf("%s: нет счётчика", it.Text)
		}
	}
	// Отрицание — «category != active».
	if r := sg(t, s, "status != |"); r.Items[len(r.Items)-1].Text != "category != active" {
		t.Errorf("при != : %+v", r.Items[len(r.Items)-1])
	}
	if r := sg(t, s, "status NOT IN (|"); r.Items[len(r.Items)-1].Text != "category != active" {
		t.Errorf("при NOT IN: %+v", r.Items[len(r.Items)-1])
	}
	// Фильтр по префиксу — по подписи и по началу слова.
	r = sg(t, s, "status = in|")
	if len(r.Items) < 2 || r.Items[0].Text != "In Progress" {
		t.Errorf("префикс «in»: %v", texts(r))
	}
	// Вхождение идёт после начала слова: «Waiting for Owner» содержит «in», но стоит после «In Progress».
	if it := find(r, "Waiting for Owner"); it == nil || r.Items[0].Text != "In Progress" {
		t.Errorf("вхождение после префикса: %v", texts(r))
	}
	// Нет совпадений — пусто, ярлык «category = active» тоже не навязывается.
	if r = sg(t, s, "status = zzz|"); len(r.Items) != 0 {
		t.Errorf("zzz: %v", texts(r))
	}
	// В списке IN пробела после значения нет, ярлык заменяет весь список.
	r = sg(t, s, `status IN ("Backlog", |`)
	if r.Context != "value" {
		t.Fatalf("контекст в списке: %q", r.Context)
	}
	if it := find(r, "Done"); it == nil || it.Insert != "Done" {
		t.Errorf("значение в списке: %+v", it)
	}
	if last := r.Items[len(r.Items)-1]; last.Kind != "shortcut" || last.From != 0 {
		t.Errorf("ярлык в списке: %+v", last)
	}
}

func TestSuggestPositions(t *testing.T) {
	s, _ := jqlStore(t)
	// Курсор внутри кавычек: заменяется вся строка, префикс — до курсора.
	r := sg(t, s, `status = "In Pr|ogress" AND type = bug`)
	if r.Prefix != "In Pr" || r.Context != "value" {
		t.Fatalf("внутри кавычек: prefix %q, контекст %q", r.Prefix, r.Context)
	}
	it := find(r, "In Progress")
	if it == nil || it.From != 9 || it.To != 22 {
		t.Fatalf("In Progress: %+v", it)
	}
	// Тот же запрос — вставка даёт целую строку и не ломает хвост.
	q := `status = "In Progress" AND type = bug`
	rs := []rune(`status = "In Pr` + `ogress" AND type = bug`)
	got := string(rs[:it.From]) + strings.TrimRight(it.Insert, " ") + string(rs[it.To:])
	if got != q {
		t.Errorf("после вставки: %q", got)
	}
	// Незакрытая кавычка при наборе — не ошибка подсказки.
	r = sg(t, s, `status = "In P|`)
	if r.Context != "value" || find(r, "In Progress") == nil {
		t.Errorf("незакрытая кавычка: %v %s", texts(r), r.Context)
	}
	if it := find(r, "In Progress"); it.From != 9 || it.To != 14 {
		t.Errorf("незакрытая кавычка, span: %+v", it)
	}
	// Курсор сразу за закрытой строкой — дальше AND/OR, а не значения.
	r = sg(t, s, `status = "Backlog"|`)
	if r.Context != "keyword" || find(r, "AND") == nil {
		t.Errorf("за закрытой строкой: %s %v", r.Context, texts(r))
	}
	// Курсор в середине слова: заменяется слово целиком, префикс — до курсора.
	r = sg(t, s, "sta|tus = done")
	if r.Context != "field" || r.Prefix != "sta" {
		t.Errorf("в середине слова: %s %q", r.Context, r.Prefix)
	}
	if it := find(r, "status"); it == nil || it.From != 0 || it.To != 6 {
		t.Errorf("span слова: %+v", it)
	}
	// Всё после курсора не влияет на контекст.
	r = sg(t, s, "status = |  AND bogus bogus")
	if r.Context != "value" {
		t.Errorf("хвост после курсора: %s", r.Context)
	}
	// Позиция считается в символах: кириллица до курсора.
	r = sg(t, s, `text ~ "миграция вложений" AND sta|`)
	it = find(r, "status")
	if r.Context != "field" || it == nil || it.From != 31 || it.To != 34 {
		t.Errorf("юникод: %s %+v", r.Context, it)
	}
	// pos вне запроса — в конец; pos 0 — до всего.
	res, err := jql.JQLSuggest(context.Background(), s, "status = ", 999)
	if err != nil || res.Context != "value" || res.Pos != 9 {
		t.Errorf("pos за краем: %+v %v", res, err)
	}
	res, _ = jql.JQLSuggest(context.Background(), s, "status = ", 0)
	if res.Context != "field" {
		t.Errorf("pos 0: %s", res.Context)
	}
	// Пробелы вокруг вставки: прилипшую вставку отделяем, лишний хвост не добавляем.
	r = sg(t, s, "status =|")
	if it := find(r, "Done"); it == nil || it.Insert != " Done " {
		t.Errorf("прилипшая вставка: %+v", it)
	}
	r = sg(t, s, "status = | AND type = bug")
	if it := find(r, "Done"); it == nil || it.Insert != "Done" {
		t.Errorf("вставка перед пробелом: %+v", it)
	}
	r = sg(t, s, "(|")
	if r.Context != "field" || r.Items[0].Insert != "project " {
		t.Errorf("после скобки: %s %+v", r.Context, r.Items[0])
	}
}

func TestSuggestValuesByField(t *testing.T) {
	s, _ := jqlStore(t)
	// Проекты: ключ, название в подписи, число задач; больше задач — выше.
	r := sg(t, s, "project = |")
	infra, web := find(r, "infra"), find(r, "web")
	if infra == nil || web == nil || *infra.Count != 3 || *web.Count != 1 || infra.Category != "project" || web.Hint != "Веб-сайт" {
		t.Fatalf("проекты: %+v %+v", infra, web)
	}
	if r.Items[0].Text != "infra" {
		t.Errorf("порядок проектов: %v", texts(r))
	}
	// Найти проект можно и по названию.
	if r = sg(t, s, "project = веб|"); find(r, "web") == nil || find(r, "infra") != nil {
		t.Errorf("проект по названию: %v", texts(r))
	}
	// Метки с числом.
	r = sg(t, s, "label IN (|")
	ui, api := find(r, "ui"), find(r, "api")
	if ui == nil || api == nil || *ui.Count != 2 || *api.Count != 1 || ui.Category != "label" || ui.Insert != "ui" {
		t.Fatalf("метки: %+v %+v", ui, api)
	}
	// Исполнители: currentUser() сверху, у каждого счётчик.
	r = sg(t, s, "assignee = |")
	if r.Items[0].Text != "currentUser()" || r.Items[0].Kind != "function" {
		t.Errorf("assignee: первым currentUser(): %v", texts(r))
	}
	if it := find(r, "claude-a"); it == nil || *it.Count != 1 || it.Hint != "agent" {
		t.Errorf("исполнитель: %+v", it)
	}
	if it := find(r, store.Owner); it == nil || it.Hint != "owner" {
		t.Errorf("владелец: %+v", it)
	}
	// Спринты: функции и именные; идущий с состоянием и числом.
	r = sg(t, s, "sprint = |")
	sp := find(r, "Спринт 1")
	if sp == nil || sp.Hint != "active" || *sp.Count != 1 || sp.Insert != `"Спринт 1" ` || find(r, "openSprints()") == nil {
		t.Errorf("спринты: %+v %v", sp, texts(r))
	}
	// Релизы.
	r = sg(t, s, "fixVersion = |")
	if it := find(r, "1.0"); it == nil || it.Category != "release" || *it.Count != 1 || !strings.HasPrefix(it.Hint, "unreleased") || find(r, "releasedVersions()") == nil {
		t.Errorf("релизы: %+v %v", it, texts(r))
	}
	// Тип, приоритет, категория со счётчиками.
	r = sg(t, s, "type = |")
	if it := find(r, "bug"); it == nil || *it.Count != 1 || len(r.Items) != len(store.TaskTypes) {
		t.Errorf("типы: %+v %v", it, texts(r))
	}
	r = sg(t, s, "priority >= |")
	if it := find(r, "P0"); it == nil || *it.Count != 1 || it.Hint != "Highest" || len(r.Items) != 4 {
		t.Errorf("приоритеты: %+v %v", it, texts(r))
	}
	r = sg(t, s, "category = |")
	if it := find(r, "done"); it == nil || *it.Count != 1 || len(r.Items) != 5 {
		t.Errorf("категории: %+v %v", it, texts(r))
	}
	// parent — эпики, key — последние задачи; ключ и название.
	r = sg(t, s, "key = |")
	if len(r.Items) == 0 || r.Items[0].Category != "issue" || r.Items[0].Hint == "" {
		t.Errorf("key: %+v", r.Items)
	}
}

// Каждая подсказка, вставленная в запрос, должна оставлять его разбираемым или
// хотя бы не ломать то, что было до неё: проверяем на значениях всех полей.
func TestSuggestInsertCompiles(t *testing.T) {
	s, _ := jqlStore(t)
	for _, f := range []string{"project", "status", "category", "type", "label", "assignee", "priority", "sprint", "fixVersion"} {
		q := f + " = "
		r := sg(t, s, q+"|")
		for _, it := range r.Items {
			if it.Kind == "shortcut" {
				continue
			}
			rs := []rune(q)
			full := strings.TrimSpace(string(rs[:it.From]) + it.Insert + string(rs[it.To:]))
			if _, err := jql.CompileJQL(s.DB, s.Dialect, full, s.Now()); err != nil {
				t.Errorf("%q → %q не разбирается: %v", q, full, err)
			}
		}
	}
	// Ярлык «category = active» заменяет условие и тоже разбирается.
	r := sg(t, s, "status = |")
	last := r.Items[len(r.Items)-1]
	rs := []rune("status = ")
	if _, err := jql.CompileJQL(s.DB, s.Dialect, string(rs[:last.From])+last.Insert+string(rs[last.To:]), s.Now()); err != nil {
		t.Errorf("ярлык: %v", err)
	}
}

func TestSuggestError(t *testing.T) {
	s, _ := jqlStore(t)
	r := sg(t, s, "project = nosuch|")
	if r.Error == nil || r.Error.Pos != 11 || !strings.Contains(r.Error.Message, "nosuch") {
		t.Errorf("project = nosuch: %+v", r.Error)
	}
	// Ошибка называет позицию и после ведущих пробелов — в символах исходной строки.
	r = sg(t, s, "   project = nosuch")
	if r.Error == nil || r.Error.Pos != 14 {
		t.Errorf("со сдвигом: %+v", r.Error)
	}
	r = sg(t, s, "colour = x")
	if r.Error == nil || r.Error.Pos != 1 {
		t.Errorf("неизвестное поле: %+v", r.Error)
	}
	// Недописанный запрос — ошибка в конце, подсказка при этом работает.
	r = sg(t, s, "status =|")
	if r.Error == nil || r.Error.Pos != 9 || r.Context != "value" || len(r.Items) == 0 {
		t.Errorf("недописанный: %+v %s %d", r.Error, r.Context, len(r.Items))
	}
	// Незакрытая кавычка — тоже с позицией.
	r = sg(t, s, `type = "bu|`)
	if r.Error == nil || r.Error.Pos != 8 {
		t.Errorf("кавычка: %+v", r.Error)
	}
	// Хороший запрос и пустой — без ошибки.
	for _, q := range []string{"type = bug|", "|", "   |", "project = infra ORDER BY priority DESC|"} {
		if r := sg(t, s, q); r.Error != nil {
			t.Errorf("%q: ошибка %+v", q, r.Error)
		}
	}
	// Слишком длинный запрос — отказ, а не подсказка.
	if _, err := jql.JQLSuggest(context.Background(), s, strings.Repeat("a", jql.JqlMaxLen+1), -1); i18n.ErrCode(err) != 400 {
		t.Errorf("длинный запрос: %v", err)
	}
}

func TestSuggestLimitAndPrefixOrder(t *testing.T) {
	s, _ := jqlStore(t)
	ctx := context.Background()
	for i := 0; i < 30; i++ {
		store.Must(t, store.ErrOnly(s.CreateLabel(ctx, store.LabelInput{Key: fmt.Sprintf("lbl%02d", i), Author: "test"})))
	}
	r := sg(t, s, "label = |")
	if len(r.Items) != jql.SuggestMax {
		t.Errorf("при 32 метках: %d вариантов, ждали %d", len(r.Items), jql.SuggestMax)
	}
	// Префикс сначала: «ui» в начале слова идёт раньше вхождения.
	r = sg(t, s, "label = l|")
	if len(r.Items) != jql.SuggestMax || !strings.HasPrefix(r.Items[0].Text, "lbl") {
		t.Errorf("префикс «l»: %d %v", len(r.Items), texts(r))
	}
	// Статусов с shortcut тоже не больше 20, а ярлык остаётся последним.
	wf := []workflow.WStatus{}
	for i := 0; i < 25; i++ {
		cat := "active"
		if i == 0 {
			cat = "backlog"
		}
		wf = append(wf, workflow.WStatus{Key: fmt.Sprintf("s%02d", i), Label: fmt.Sprintf("State %02d", i), Category: cat})
	}
	if _, err := s.CreateWorkflow(ctx, store.WorkflowInput{Name: "Big", Statuses: wf, Author: "test"}); err != nil {
		t.Fatalf("процесс: %v", err)
	}
	r = sg(t, s, "status = |")
	if len(r.Items) != jql.SuggestMax || r.Items[len(r.Items)-1].Kind != "shortcut" {
		t.Errorf("статусов %d, последний %+v", len(r.Items), r.Items[len(r.Items)-1])
	}
}

func TestSuggestREST(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "один", "project": "infra", "type": "bug", "author": "владелец"}, 201)
	var r jql.Suggestion
	body := call(t, srv, "GET", "/api/jql/suggest?"+url.Values{"q": {"type = b"}, "pos": {"8"}}.Encode(), nil, 200)
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatal(err)
	}
	if r.Context != "value" || r.Prefix != "b" || find(&r, "bug") == nil || *find(&r, "bug").Count != 1 {
		t.Errorf("REST: %s", body)
	}
	// Без pos — курсор в конце; пустой q — поля.
	json.Unmarshal(call(t, srv, "GET", "/api/jql/suggest?q=status+%3D+", nil, 200), &r)
	if r.Context != "value" || r.Pos != 9 {
		t.Errorf("без pos: %+v", r)
	}
	json.Unmarshal(call(t, srv, "GET", "/api/jql/suggest", nil, 200), &r)
	if r.Context != "field" || len(r.Items) == 0 {
		t.Errorf("пустой q: %+v", r)
	}
	// Поле items — всегда массив, не null.
	if b := call(t, srv, "GET", "/api/jql/suggest?q=title+~+", nil, 200); !strings.Contains(string(b), `"items": []`) && !strings.Contains(string(b), `"items":[]`) {
		t.Errorf("items у пустой подсказки: %s", b)
	}
	call(t, srv, "GET", "/api/jql/suggest?q=a&pos=x", nil, 400)
	call(t, srv, "GET", "/api/jql/suggest?q=a&pos=-1", nil, 400)
	call(t, srv, "GET", "/api/jql/suggest?q="+strings.Repeat("a", jql.JqlMaxLen+1), nil, 400)
}

// ≤ 50 мс на базе стенда (≈ 200 задач): берём вдвое больше и лучшее из трёх.
func TestSuggestSpeed(t *testing.T) {
	s, _ := jqlStore(t)
	for i := 0; i < 250; i++ {
		store.Mk(t, s, fmt.Sprintf("задача %d", i), func(n *store.NewTask) {
			n.Project = "infra"
			n.Tags = []string{"ui"}
			n.Assignee = fmt.Sprintf("agent-%d", i%7)
		})
	}
	for _, q := range []string{"status = |", "assignee = |", "label = |", "project IN (|", "sprint = |", "fixVersion = |", "category = |", "|", "type = bug AND status = in|"} {
		best := time.Hour
		for i := 0; i < 3; i++ {
			start := time.Now()
			sg(t, s, q)
			if d := time.Since(start); d < best {
				best = d
			}
		}
		if best > 50*time.Millisecond {
			t.Errorf("%q: %v, больше 50 мс", q, best)
		}
	}
}
