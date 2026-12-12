package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Ревью r5, S5: get_roadmap объявляет project обязательным — handler без него падает.
func TestMCPRoadmapProjectIsRequiredR5S5(t *testing.T) {
	srv := newTestServer(t)
	mcpCall(t, srv, "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "0"},
	})
	res := mcpCall(t, srv, "tools/list", map[string]any{})
	for _, x := range res["tools"].([]any) {
		tool := x.(map[string]any)
		if tool["name"] != "get_roadmap" {
			continue
		}
		schema := tool["inputSchema"].(map[string]any)
		req, _ := schema["required"].([]any)
		found := false
		for _, r := range req {
			found = found || r == "project"
		}
		desc, _ := json.Marshal(schema["properties"])
		if !found || strings.Contains(string(desc), "игнорируется") {
			t.Fatalf("get_roadmap: project не обязателен или назван игнорируемым: %s", desc)
		}
		return
	}
	t.Fatal("нет инструмента get_roadmap")
}

// S3: разделитель токенов в названии не открывает атрибуты ссылки; в заголовок его не принимают.
func TestMarkdownTitleCannotInjectAttributesR5S3(t *testing.T) {
	refs := &mdRefs{
		key: func(id int64) (string, string, bool) {
			return "INF-2", "0 x\" onmouseover=\"y <b>", true
		},
		prefix: func(string) bool { return true },
	}
	out := string(renderMarkdownRefs("см. https://example.com/a и #2", refs))
	if strings.Contains(out, `title="<a`) || strings.Contains(out, `" onmouseover="`) || strings.Contains(out, "<b>") {
		t.Fatalf("атрибуты открыты: %s", out)
	}
	if !strings.Contains(out, `title="0 x&#34; onmouseover=&#34;y &lt;b&gt;"`) {
		t.Fatalf("название не экранировано как ждали: %s", out)
	}
	s := store.NewTestStore(t)
	if _, err := s.Create(context.Background(), store.NewTask{Title: "ab", Author: "test"}); err == nil || !strings.Contains(err.Error(), "U+E000") {
		t.Fatalf("заголовок с U+E000 принят: %v", err)
	}
	id := store.Mk(t, s, "ok")
	bad := "xy"
	if _, err := s.Update(context.Background(), id, store.Patch{Title: &bad, Author: "test"}); err == nil {
		t.Fatal("переименование в заголовок с U+E000 принято")
	}
}

// S4: ключ рядом с кавычками-ёлочками, тире, многоточием и неразрывным пробелом — ссылка;
// рядом с буквой любого алфавита — нет.
func TestMarkdownKeysNextToNonASCIIR5S4(t *testing.T) {
	refs := &mdRefs{prefix: func(p string) bool { return p == "DOSKA" }}
	link := `<a href="/browse/DOSKA-12">DOSKA-12</a>`
	for _, in := range []string{"«DOSKA-12»", "—DOSKA-12", "DOSKA-12…", "a DOSKA-12", "(DOSKA-12)", "DOSKA-12, ок", "„DOSKA-12“"} {
		if out := string(renderMarkdownRefs(in, refs)); !strings.Contains(out, link) {
			t.Errorf("%q не стал ссылкой: %s", in, out)
		}
	}
	for _, in := range []string{"ДDOSKA-12", "xDOSKA-12", "DOSKA-12я", "DOSKA-123x", "a/DOSKA-12", "DOSKA-12-1"} {
		if out := string(renderMarkdownRefs(in, refs)); strings.Contains(out, "<a ") {
			t.Errorf("%q стал ссылкой: %s", in, out)
		}
	}
}

// S1+S2: if_updated_at по ключу действует, чужой ключ — 400, устаревшая версия — 409.
func TestPlanIfUpdatedAtByKeyAndConflictR5(t *testing.T) {
	s, cur, _, _ := store.D46Store(t)
	ctx := context.Background()
	srv := d48Server(t, s)
	a := store.D46Task(t, s, "Первая", "backlog", nil)
	b := store.D46Task(t, s, "Вторая", "backlog", nil)
	ta, _ := s.Get(ctx, a)
	tb, _ := s.Get(ctx, b)
	url := "/api/sprints/" + store.Itoa(cur.ID) + "/plan"
	// Ключ в карте: устаревшая версия отказывает 409 и ничего не пишет.
	call(t, srv, "POST", url, map[string]any{"add": []any{ta.Key, tb.Key}, "author": "claude-test",
		"if_updated_at": map[string]string{ta.Key: "2020-01-01T00:00:00.000Z"}}, 409)
	for _, id := range []int64{a, b} {
		if tk, _ := s.Get(ctx, id); tk.SprintID != nil {
			t.Fatalf("задача #%d попала в спринт вопреки 409", id)
		}
	}
	// Тело ошибки называет задачу и помечает конфликт.
	var e struct {
		Failures []store.BulkFailure `json:"failures"`
	}
	json.Unmarshal(call(t, srv, "POST", url, map[string]any{"add": []any{a}, "author": "claude-test",
		"if_updated_at": map[string]string{store.Itoa(a): "2020-01-01T00:00:00.000Z"}}, 409), &e)
	if len(e.Failures) != 1 || e.Failures[0].ID != a || !e.Failures[0].Conflict {
		t.Fatalf("failures: %+v", e.Failures)
	}
	// Свежая версия — проходит, ключ в нижнем регистре тоже.
	call(t, srv, "POST", url, map[string]any{"add": []any{a}, "author": "claude-test",
		"if_updated_at": map[string]string{strings.ToLower(ta.Key): ta.UpdatedAt}}, 200)
	// Запись про задачу вне пакета и про несуществующую — 400, а не молчание.
	call(t, srv, "POST", url, map[string]any{"add": []any{b}, "author": "claude-test",
		"if_updated_at": map[string]string{ta.Key: ta.UpdatedAt}}, 400)
	call(t, srv, "POST", url, map[string]any{"add": []any{b}, "author": "claude-test",
		"if_updated_at": map[string]string{"NOPE-99": "x"}}, 400)
	// Конфликт одной и отказ правила другой: пакет всё равно отвечает 409.
	_, err := s.Plan(ctx, cur.ID, store.PlanInput{Add: []int64{b}, Author: "claude-test", IfUpdatedAt: map[string]string{store.Itoa(b): "2020"}})
	if code := i18n.ErrCode(err); code != 409 {
		t.Fatalf("Plan: код %d, ошибка %v", code, err)
	}
}

// S7: отмена начатой задачи, только что добавленной в спринт, проходит одним вызовом и
// не меняет статус; без if_updated_at и после чужой правки — отказ, и ничего не пишется.
func TestPlanUndoStartedTaskR5S7(t *testing.T) {
	s, cur, _, _ := store.D46Store(t)
	ctx := context.Background()
	srv := d48Server(t, s)
	// Начатая задача без спринта (так её показывает панель бэклога): записью в базу, обычным путём из спринта её не вынуть.
	started := store.D46Task(t, s, "Начатая", "in_progress", cur)
	store.Must(t, store.ErrOnly(s.DB.Exec(`UPDATE tasks SET sprint = NULL WHERE id = ?`, started)))
	plain := store.D46Task(t, s, "Обычная", "backlog", nil)
	url := "/api/sprints/" + store.Itoa(cur.ID) + "/plan"
	var added store.PlanResult
	json.Unmarshal(call(t, srv, "POST", url, map[string]any{"add": []any{started, plain}, "author": "claude-test"}, 200), &added)
	stamps := map[string]string{}
	for _, tk := range added.Tasks {
		stamps[store.Itoa(tk.ID)] = tk.UpdatedAt
	}
	if tk, _ := s.Get(ctx, started); tk.Status != "in_progress" || tk.SprintID == nil {
		t.Fatalf("начатая после добавления: %+v", tk)
	}
	// Обычное снятие начатой отказывает, а с undo — нет, и всё это одной транзакцией.
	call(t, srv, "POST", url, map[string]any{"remove": []any{started}, "author": "claude-test"}, 400)
	call(t, srv, "POST", url, map[string]any{"remove": []any{started, plain}, "undo": true, "author": "claude-test"}, 400) // без if_updated_at
	call(t, srv, "POST", url, map[string]any{"remove": []any{started, plain}, "undo": true, "author": "claude-test",
		"if_updated_at": map[string]string{store.Itoa(started): "2020", store.Itoa(plain): stamps[store.Itoa(plain)]}}, 409)
	if tk, _ := s.Get(ctx, plain); tk.SprintID == nil {
		t.Fatal("обычная откатилась, хотя группа должна быть всё или ничего")
	}
	call(t, srv, "POST", url, map[string]any{"remove": []any{started, plain}, "undo": true, "author": "claude-test", "if_updated_at": stamps}, 200)
	if tk, _ := s.Get(ctx, started); tk.SprintID != nil || tk.Status != "in_progress" {
		t.Fatalf("начатая после отмены: %+v", tk)
	}
	if tk, _ := s.Get(ctx, plain); tk.SprintID != nil || tk.Status != "backlog" {
		t.Fatalf("обычная после отмены: %+v", tk)
	}
	// undo не отменяет замок для того, что не remove: начатую из чужого пакета не вынуть без метки.
	again := store.D46Task(t, s, "Ещё начатая", "in_progress", cur)
	call(t, srv, "POST", url, map[string]any{"remove": []any{again}, "author": "claude-test"}, 400)
}

// S6: отчёты по спринтам не требуют проекта; поле «Sprint» задачи без проекта правится.
func TestSprintReportsAndPickerWithoutProjectR5S6(t *testing.T) {
	srv, st := browseEnv(t)
	free := store.Mk(t, st, "Без проекта")
	ck := login(t, srv)
	_, body := do(t, "GET", srv.URL+"/reports?project=nope", "", withCk(ck))
	if !strings.Contains(body, "<h2>Burndown") || !strings.Contains(body, "<h2>Velocity</h2>") {
		t.Errorf("отчёты по спринтам без проекта не показаны")
	}
	_, page := do(t, "GET", srv.URL+"/browse/"+store.Itoa(free), "", withCk(ck))
	if !strings.Contains(page, `data-field="sprint" data-kind="list" data-search tabindex="0"`) {
		t.Errorf("поле Sprint у задачи без проекта не правится")
	}
}
