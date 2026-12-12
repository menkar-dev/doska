package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func checklistBoard(t *testing.T) (*Store, *httptest.Server) {
	t.Helper()
	st, err := openMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"alpha", "beta"} {
		if _, err := st.CreateProject(context.Background(), ProjectInput{Key: k, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	h, err := newHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return st, srv
}

// dodAdd — два пункта для правки списка задачи: обязательный и нет.
var dodAdd = map[string]any{"add": []map[string]any{{"text": "Tests green", "required": true}, {"text": "Docs updated"}}}

func newTaskIn(t *testing.T, srv *httptest.Server, project string) int64 {
	t.Helper()
	var task Task
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "T", "project": project}, 201), &task)
	return task.ID
}

func rawTask(t *testing.T, srv *httptest.Server, id int64) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	b := call(t, srv, "GET", "/api/tasks/"+itoa(id), nil, 200)
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func blockOf(t *testing.T, srv *httptest.Server, id int64, key string) *ChecklistBlock {
	t.Helper()
	var d struct {
		Fields map[string]*ChecklistBlock `json:"fields"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/"+itoa(id), nil, 200), &d)
	return d.Fields[key]
}

func patchList(t *testing.T, srv *httptest.Server, id int64, field string, op map[string]any, code int) string {
	t.Helper()
	return string(call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"author": "dev", "fields": map[string]any{field: op}}, code))
}

// itemID — id пункта по тексту.
func itemID(t *testing.T, b *ChecklistBlock, text string) string {
	t.Helper()
	for _, it := range b.Items {
		if it.Text == text {
			return it.ID
		}
	}
	t.Fatalf("нет пункта %q в %+v", text, b)
	return ""
}

func clTexts(b *ChecklistBlock) string {
	var out []string
	for _, it := range b.Items {
		s := it.Text
		if it.Required {
			s += "*"
		}
		if it.Done {
			s += "+"
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

// Проект с выключенными списками: ни блоков в JSON, ни правок, в настройке только переключатель и режим.
func TestChecklistOffByDefault(t *testing.T) {
	_, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	m := rawTask(t, srv, id)
	if _, ok := m["fields"]; ok {
		t.Fatalf("fields в JSON задачи выключенного проекта: %s", m["fields"])
	}
	if _, ok := m["custom"]; ok {
		t.Fatal("custom утёк в JSON")
	}
	if body := patchList(t, srv, id, "cf_dod", dodAdd, 400); !strings.Contains(body, "off") {
		t.Fatalf("отказ без причины: %s", body)
	}
	raw := string(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200))
	if strings.Contains(raw, "items") {
		t.Fatalf("в настройке проекта остались пункты: %s", raw)
	}
	var cl map[string]ChecklistView
	json.Unmarshal([]byte(raw), &cl)
	for _, k := range []string{"cf_dor", "cf_dod"} {
		if v, ok := cl[k]; !ok || v.Enabled || v.Mode != "none" {
			t.Errorf("%s по умолчанию: %+v", k, v)
		}
	}
	call(t, srv, "GET", "/api/projects/nope/checklists", nil, 404)
}

// Включён один список — у задачи появляется его пустой блок; второй выключен; режимы независимы.
func TestChecklistSwitchesAreIndependent(t *testing.T) {
	_, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	other := newTaskIn(t, srv, "beta")
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "block"}}, 200)
	if b := blockOf(t, srv, id, "cf_dod"); b == nil || len(b.Items) != 0 || b.Progress.Total != 0 {
		t.Fatalf("новая задача: ждали пустой список, %+v", b)
	}
	if b := blockOf(t, srv, id, "cf_dor"); b != nil {
		t.Fatalf("DoR выключен, но блок есть: %+v", b)
	}
	patchList(t, srv, id, "cf_dor", dodAdd, 400)
	patchList(t, srv, id, "cf_dod", dodAdd, 200)
	if b := blockOf(t, srv, id, "cf_dod"); b.Progress.Total != 2 || b.Progress.RequiredLeft != 1 {
		t.Fatalf("после add: %+v", b)
	}
	if _, ok := rawTask(t, srv, other)["fields"]; ok {
		t.Fatal("блок появился в проекте без записи")
	}
	patchList(t, srv, other, "cf_dod", dodAdd, 400)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	var cl map[string]ChecklistView
	json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200), &cl)
	if cl["cf_dor"].Mode != "warn" || cl["cf_dod"].Mode != "block" || !cl["cf_dor"].Enabled || !cl["cf_dod"].Enabled {
		t.Fatalf("режимы: %+v", cl)
	}
	// Выключение прячет блок, но пункты задачи остаются и возвращаются при включении.
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": false, "mode": "block"}}, 200)
	if b := blockOf(t, srv, id, "cf_dod"); b != nil {
		t.Fatalf("выключенный список виден: %+v", b)
	}
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "block"}}, 200)
	if b := blockOf(t, srv, id, "cf_dod"); b == nil || b.Progress.Total != 2 {
		t.Fatalf("пункты потерялись при выключении: %+v", b)
	}
}

// Пункты пишутся в задаче: добавить, переименовать, сделать обязательным, переставить, удалить; история.
func TestChecklistPerIssueEdits(t *testing.T) {
	st, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "none"}}, 200)
	id, id2 := newTaskIn(t, srv, "alpha"), newTaskIn(t, srv, "alpha")
	patchList(t, srv, id, "cf_dod", map[string]any{"add": []map[string]any{{"text": "A", "required": true}, {"text": "B"}, {"text": "C"}}}, 200)
	b := blockOf(t, srv, id, "cf_dod")
	a, bb, c := itemID(t, b, "A"), itemID(t, b, "B"), itemID(t, b, "C")
	if a == bb || len(a) == 0 {
		t.Fatalf("id пунктов: %q %q", a, bb)
	}
	patchList(t, srv, id, "cf_dod", map[string]any{"edit": []map[string]any{{"id": bb, "text": "B2", "required": true}}}, 200)
	patchList(t, srv, id, "cf_dod", map[string]any{"move": []map[string]any{{"id": c, "to": 0}}}, 200)
	patchList(t, srv, id, "cf_dod", map[string]any{"remove": []string{a}, "check": []string{c}}, 200)
	if got := clTexts(blockOf(t, srv, id, "cf_dod")); got != "C+,B2*" {
		t.Fatalf("список: %s", got)
	}
	if b := blockOf(t, srv, id2, "cf_dod"); len(b.Items) != 0 {
		t.Fatalf("пункты утекли в другую задачу: %+v", b)
	}
	// Удалённый пункт не трогается, а пустой текст и неизвестный id — отказ без записи.
	patchList(t, srv, id, "cf_dod", map[string]any{"check": []string{a}}, 400)
	patchList(t, srv, id, "cf_dod", map[string]any{"add": []map[string]any{{"text": "  "}}}, 400)
	patchList(t, srv, id, "cf_dod", map[string]any{"edit": []map[string]any{{"id": "nope", "text": "x"}}}, 400)
	patchList(t, srv, id, "cf_dod", map[string]any{"add": []map[string]any{{"text": strings.Repeat("x", 201)}}}, 400)
	if got := clTexts(blockOf(t, srv, id, "cf_dod")); got != "C+,B2*" {
		t.Fatalf("отказ записался: %s", got)
	}
	d, err := st.Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var evs []string
	for _, e := range d.Log {
		if strings.HasPrefix(e.Text, "Done: ") {
			evs = append(evs, e.Text)
		}
	}
	for _, w := range []string{"Done: + A", "Done: + B", "Done: B → B2", "Done: B2 — required", "Done: − A", "Done: ☑ C"} {
		if !strings.Contains(strings.Join(evs, "\n"), w) {
			t.Errorf("нет события %q в %q", w, evs)
		}
	}
	// Удаление последнего пункта убирает список из custom.
	patchList(t, srv, id, "cf_dod", map[string]any{"remove": []string{c, bb}}, 200)
	if got, _ := st.Get(context.Background(), id); strings.Contains(got.Custom, "cf_dod") {
		t.Fatalf("custom: %s", got.Custom)
	}
	// Не больше 30 пунктов.
	many := make([]map[string]any, 31)
	for i := range many {
		many[i] = map[string]any{"text": "t" + itoa(int64(i))}
	}
	if body := patchList(t, srv, id, "cf_dod", map[string]any{"add": many}, 400); !strings.Contains(body, "30") {
		t.Fatalf("31 пункт: %s", body)
	}
}

func TestChecklistConcurrentTicksAndHistory(t *testing.T) {
	st, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "none"}}, 200)
	patchList(t, srv, id, "cf_dod", dodAdd, 200)
	b := blockOf(t, srv, id, "cf_dod")
	ids := map[string]string{"tests": itemID(t, b, "Tests green"), "docs": itemID(t, b, "Docs updated")}
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, item := range []string{"tests", "docs"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := st.Update(ctx, id, Patch{Author: "dev-" + item, Fields: map[string]ChecklistOps{"cf_dod": {Check: []string{ids[item]}}}}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if b := blockOf(t, srv, id, "cf_dod"); b.Progress.Done != 2 {
		t.Fatalf("обе отметки должны пережить: %+v", b)
	}
	patchList(t, srv, id, "cf_dod", map[string]any{"uncheck": []string{ids["docs"]}}, 200)
	// Повторная отметка без изменения — не событие.
	patchList(t, srv, id, "cf_dod", map[string]any{"uncheck": []string{ids["docs"]}}, 200)
	d, err := st.Detail(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var evs []string
	for _, e := range d.Log {
		if strings.HasPrefix(e.Text, "Done: ☑") || strings.HasPrefix(e.Text, "Done: ☐") {
			evs = append(evs, e.Author+"|"+e.Text)
		}
	}
	want := map[string]bool{"dev-tests|Done: ☑ Tests green": true, "dev-docs|Done: ☑ Docs updated": true, "dev|Done: ☐ Docs updated": true}
	if len(evs) != 3 {
		t.Fatalf("события: %q", evs)
	}
	for _, e := range evs {
		if !want[e] {
			t.Errorf("лишнее событие %q", e)
		}
	}
	// Конфликт по if_updated_at работает и для правок списка.
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"if_updated_at": "2000-01-01T00:00:00.000Z",
		"fields": map[string]any{"cf_dod": map[string]any{"check": []string{ids["docs"]}}}}, 409)
	if b := blockOf(t, srv, id, "cf_dod"); b.Progress.Done != 1 {
		t.Fatalf("отметка при конфликте записалась: %+v", b)
	}
}

func TestChecklistInvalidPut(t *testing.T) {
	_, srv := checklistBoard(t)
	if body := string(call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "strict"}}, 400)); !strings.Contains(body, "mode") {
		t.Errorf("плохой режим: %s", body)
	}
	// Пункты в настройке проекта больше не принимаются.
	if body := string(call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "items": []map[string]any{{"id": "a", "text": "A"}}}}, 400)); !strings.Contains(body, "items") {
		t.Errorf("items в настройке: %s", body)
	}
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_nope": map[string]any{"enabled": false}}, 400)
	call(t, srv, "PUT", "/api/projects/nope/checklists", map[string]any{"cf_dod": map[string]any{"enabled": false}}, 404)
	var cl map[string]ChecklistView
	json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200), &cl)
	if cl["cf_dod"].Enabled {
		t.Fatalf("отказанный PUT записался: %+v", cl["cf_dod"])
	}
	// Включить список без пунктов можно: пункты пишутся в задачах.
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
}

func TestChecklistMCP(t *testing.T) {
	_, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	tool := func(name string, args map[string]any) (string, bool) {
		return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
	}
	txt, bad := tool("get_workflow", map[string]any{"project": "alpha"})
	if bad {
		t.Fatal(txt)
	}
	var wf struct {
		Checklists map[string]ChecklistView `json:"checklists"`
	}
	json.Unmarshal([]byte(txt), &wf)
	if !wf.Checklists["cf_dod"].Enabled || wf.Checklists["cf_dod"].Mode != "warn" || wf.Checklists["cf_dor"].Enabled || strings.Contains(txt, `"items"`) {
		t.Fatalf("get_workflow: %s", txt)
	}
	if txt, bad = tool("update_task", map[string]any{"id": id, "author": "claude-dev", "checklist": map[string]any{"cf_dod": dodAdd}}); bad {
		t.Fatal(txt)
	}
	tests := itemID(t, blockOf(t, srv, id, "cf_dod"), "Tests green")
	if txt, bad = tool("update_task", map[string]any{"id": id, "author": "claude-dev", "check": map[string][]string{"cf_dod": {tests}}}); bad {
		t.Fatal(txt)
	}
	txt, _ = tool("get_task", map[string]any{"id": id, "verbose": true})
	var d struct {
		Fields map[string]*ChecklistBlock `json:"fields"`
	}
	json.Unmarshal([]byte(txt), &d)
	b := d.Fields["cf_dod"]
	if b == nil || b.Progress.Done != 1 || !b.Items[0].Done || b.Items[0].By != "claude-dev" || !strings.Contains(txt, "Done: ☑ Tests green") {
		t.Fatalf("get_task: %s", txt)
	}
	if txt, bad = tool("update_task", map[string]any{"id": id, "author": "claude-dev", "checklist": map[string]any{"cf_dod": map[string]any{"uncheck": []string{tests}, "remove": []string{tests}}}}); bad {
		t.Fatal(txt)
	}
	if b := blockOf(t, srv, id, "cf_dod"); clTexts(b) != "Docs updated" {
		t.Fatalf("после remove: %s", clTexts(b))
	}
	if txt, bad = tool("update_task", map[string]any{"id": id, "author": "claude-dev", "checklist": map[string]any{"cf_dor": dodAdd}}); !bad {
		t.Fatalf("правка выключенного списка принята: %s", txt)
	}
	tid := newTaskIn(t, srv, "beta")
	if txt, _ = tool("get_task", map[string]any{"id": tid}); strings.Contains(txt, `"fields"`) {
		t.Fatalf("блок в проекте без списков: %s", txt)
	}
}

// Миграция №27 на базе с данными: задачи на месте, custom — пустой объект, поля посеяны выключенными.
func TestChecklistMigration27KeepsData(t *testing.T) {
	skipPG(t, "user_version и файл — только SQLite")
	path := t.TempDir() + "/m.db"
	s, err := openFile(t, path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(context.Background(), ProjectInput{Key: "alpha", Author: "t"}); err != nil {
		t.Fatal(err)
	}
	tk, err := s.Create(context.Background(), NewTask{Title: "Живая", Project: "alpha", Author: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP TABLE fields; DROP INDEX sessions_user; ALTER TABLE sessions DROP COLUMN user_id; DROP TABLE project_members; DROP TABLE users; ALTER TABLE tasks DROP COLUMN custom; PRAGMA user_version = 26`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = openFile(t, path, 0); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Get(context.Background(), tk.ID)
	if err != nil || got.Title != "Живая" || got.Custom != "{}" || got.Fields != nil {
		t.Fatalf("задача после миграции: %+v, %v", got, err)
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM fields WHERE type = 'checklist' AND config = '{"projects":{}}'`).Scan(&n)
	if n != 2 {
		t.Fatalf("посев fields: %d строк", n)
	}
}

// Шаблоны прежней модели (и посев TRACKER) снимаются на старте; переключатель и режим остаются.
// Отметки прежнего формата в задаче читаются как пустой список.
func TestChecklistOldTemplatesDropped(t *testing.T) {
	st, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	if _, err := st.db.Exec(`UPDATE fields SET config = ? WHERE key = 'cf_dod'`,
		`{"projects":{"alpha":{"enabled":true,"mode":"warn","items":[{"id":"tests","text":"T","required":true}],"future":7}},"x":1}`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE tasks SET custom = ? WHERE id = ?`, `{"cf_dod":{"tests":{"done":true,"by":"a","at":"b"}}}`, id); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := st.DropChecklistTemplates(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	var cfg string
	st.db.QueryRow(`SELECT config FROM fields WHERE key = 'cf_dod'`).Scan(&cfg)
	if strings.Contains(cfg, `"items"`) || !strings.Contains(cfg, `"future"`) || !strings.Contains(cfg, `"x"`) || !strings.Contains(cfg, `"warn"`) {
		t.Fatalf("config: %s", cfg)
	}
	if b := blockOf(t, srv, id, "cf_dod"); b == nil || len(b.Items) != 0 {
		t.Fatalf("старые отметки: %+v", b)
	}
	// Задача прежнего формата проходит DoD и принимает новые пункты.
	patchList(t, srv, id, "cf_dod", dodAdd, 200)
	if b := blockOf(t, srv, id, "cf_dod"); b.Progress.Total != 2 {
		t.Fatalf("после add: %+v", b)
	}
}

// Удаление проекта чистит его настройку: новый проект с тем же ключом стартует с выключенными списками.
func TestChecklistDroppedWithProject(t *testing.T) {
	st, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{
		"cf_dor": map[string]any{"enabled": true, "mode": "warn"},
		"cf_dod": map[string]any{"enabled": true, "mode": "block"},
	}, 200)
	call(t, srv, "PUT", "/api/projects/beta/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true}}, 200)
	if err := st.DeleteProject(context.Background(), "alpha", 0, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), ProjectInput{Key: "alpha", Author: "t"}); err != nil {
		t.Fatal(err)
	}
	var cl map[string]ChecklistView
	json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200), &cl)
	if cl["cf_dor"].Enabled || cl["cf_dod"].Enabled || cl["cf_dod"].Mode != "none" {
		t.Fatalf("настройка пережила удаление проекта: %+v", cl)
	}
	json.Unmarshal(call(t, srv, "GET", "/api/projects/beta/checklists", nil, 200), &cl)
	if !cl["cf_dod"].Enabled {
		t.Fatal("настройка чужого проекта потеряна")
	}
}
