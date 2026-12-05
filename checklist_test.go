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

var dodItems = []map[string]any{
	{"id": "tests", "text": "Tests green", "required": true},
	{"id": "docs", "text": "Docs updated", "required": false},
}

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

func fmtInt(n int64) string { return itoa(n) }

func blockOf(t *testing.T, srv *httptest.Server, id int64, key string) *ChecklistBlock {
	t.Helper()
	var d struct {
		Fields map[string]*ChecklistBlock `json:"fields"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/"+itoa(id), nil, 200), &d)
	return d.Fields[key]
}

// Проект с выключенными списками: ни блоков в JSON, ни отметок, списки в настройке выключены.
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
	body := string(call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"check": []string{"tests"}}}}, 400))
	if !strings.Contains(body, "off") {
		t.Fatalf("отказ без причины: %s", body)
	}
	var cl map[string]ChecklistView
	json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200), &cl)
	for _, k := range []string{"cf_dor", "cf_dod"} {
		if v, ok := cl[k]; !ok || v.Enabled || v.Mode != "none" || len(v.Items) != 0 {
			t.Errorf("%s по умолчанию: %+v", k, v)
		}
	}
	call(t, srv, "GET", "/api/projects/nope/checklists", nil, 404)
}

// Включён один список — блок только у него; второй и в JSON, и в check отсутствует; режимы независимы.
func TestChecklistSwitchesAreIndependent(t *testing.T) {
	_, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	other := newTaskIn(t, srv, "beta")
	for _, c := range []struct{ on, off string }{{"cf_dod", "cf_dor"}, {"cf_dor", "cf_dod"}} {
		mode := "block"
		if c.on == "cf_dor" {
			mode = "warn"
		}
		call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{
			c.on:  map[string]any{"enabled": true, "mode": mode, "items": dodItems},
			c.off: map[string]any{"enabled": false, "mode": "none", "items": []any{}},
		}, 200)
		if b := blockOf(t, srv, id, c.on); b == nil || b.Progress.Total != 2 || b.Progress.RequiredLeft != 1 {
			t.Fatalf("%s: блок %+v", c.on, b)
		}
		if b := blockOf(t, srv, id, c.off); b != nil {
			t.Fatalf("%s выключен, но блок есть: %+v", c.off, b)
		}
		call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"fields": map[string]any{c.off: map[string]any{"check": []string{"tests"}}}}, 400)
		call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"fields": map[string]any{c.on: map[string]any{"check": []string{"tests"}}}}, 200)
		call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"fields": map[string]any{c.on: map[string]any{"uncheck": []string{"tests"}}}}, 200)
		// Другой проект не затронут.
		if _, ok := rawTask(t, srv, other)["fields"]; ok {
			t.Fatal("блок появился в проекте без записи")
		}
		call(t, srv, "PATCH", "/api/tasks/"+itoa(other), map[string]any{"fields": map[string]any{c.on: map[string]any{"check": []string{"tests"}}}}, 400)
	}
	// После обоих проходов включён только DoR (warn), DoD выключен, но его шаблон сохранён.
	var cl map[string]ChecklistView
	json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200), &cl)
	if cl["cf_dor"].Mode != "warn" || !cl["cf_dor"].Enabled || cl["cf_dod"].Enabled || cl["cf_dod"].Mode != "none" {
		t.Fatalf("настройка: %+v", cl)
	}
	// Режимы хранятся раздельно: включаем и DoD в block, DoR остаётся warn.
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "block", "items": dodItems}}, 200)
	json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200), &cl)
	if cl["cf_dor"].Mode != "warn" || cl["cf_dod"].Mode != "block" {
		t.Fatalf("режимы: %+v", cl)
	}
}

func TestChecklistTemplateEdits(t *testing.T) {
	_, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	put := func(items ...map[string]any) {
		call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "none", "items": items}}, 200)
	}
	put(map[string]any{"id": "a", "text": "A", "required": true}, map[string]any{"id": "b", "text": "B"}, map[string]any{"id": "c", "text": "C"})
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"author": "dev", "fields": map[string]any{"cf_dod": map[string]any{"check": []string{"a", "c"}}}}, 200)
	// Переименован a, удалён b, добавлен d.
	put(map[string]any{"id": "a", "text": "A renamed", "required": true}, map[string]any{"id": "c", "text": "C"}, map[string]any{"id": "d", "text": "D"})
	b := blockOf(t, srv, id, "cf_dod")
	if len(b.Items) != 3 || b.Items[0].Text != "A renamed" || !b.Items[0].Done || b.Items[0].By != "dev" || b.Items[0].At == "" ||
		b.Items[1].ID != "c" || !b.Items[1].Done || b.Items[2].ID != "d" || b.Items[2].Done {
		t.Fatalf("после правки шаблона: %+v", b.Items)
	}
	if b.Progress.Done != 2 || b.Progress.Total != 3 || b.Progress.RequiredLeft != 0 {
		t.Fatalf("прогресс: %+v", b.Progress)
	}
	// Удалённый пункт отметить нельзя; ошибка называет id.
	body := string(call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"check": []string{"b"}}}}, 400))
	if !strings.Contains(body, `\"b\"`) && !strings.Contains(body, `"b"`) {
		t.Fatalf("ошибка не называет id: %s", body)
	}
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"uncheck": []string{"zzz"}}}}, 400)
}

func TestChecklistConcurrentTicksAndHistory(t *testing.T) {
	st, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "none", "items": dodItems}}, 200)
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, item := range []string{"tests", "docs"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := st.Update(ctx, id, Patch{Author: "dev-" + item, Fields: map[string]ChecklistOps{"cf_dod": {Check: []string{item}}}}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if b := blockOf(t, srv, id, "cf_dod"); b.Progress.Done != 2 {
		t.Fatalf("обе отметки должны пережить: %+v", b)
	}
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"author": "dev", "fields": map[string]any{"cf_dod": map[string]any{"uncheck": []string{"docs"}}}}, 200)
	// Повторная отметка без изменения — не событие.
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"author": "dev", "fields": map[string]any{"cf_dod": map[string]any{"uncheck": []string{"docs"}}}}, 200)
	d, err := st.Detail(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var evs []string
	for _, e := range d.Log {
		if strings.HasPrefix(e.Text, "Done: ") {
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
	// Конфликт по if_updated_at работает и для отметок.
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id), map[string]any{"if_updated_at": "2000-01-01T00:00:00.000Z",
		"fields": map[string]any{"cf_dod": map[string]any{"check": []string{"docs"}}}}, 409)
	if b := blockOf(t, srv, id, "cf_dod"); b.Progress.Done != 1 {
		t.Fatalf("отметка при конфликте записалась: %+v", b)
	}
}

func TestChecklistInvalidPut(t *testing.T) {
	_, srv := checklistBoard(t)
	one := []map[string]any{{"id": "a", "text": "A"}}
	long := strings.Repeat("x", 201)
	many := make([]map[string]any, 31)
	for i := range many {
		many[i] = map[string]any{"id": "i" + fmtInt(int64(i)), "text": "t"}
	}
	for name, c := range map[string]struct {
		cfg  map[string]any
		want string
	}{
		"дубль id":            {map[string]any{"enabled": true, "items": []map[string]any{{"id": "a", "text": "A"}, {"id": "a", "text": "B"}}}, "duplicate"},
		"пустой текст":        {map[string]any{"enabled": true, "items": []map[string]any{{"id": "a", "text": " "}}}, "empty text"},
		"пустой id":           {map[string]any{"enabled": true, "items": []map[string]any{{"id": "", "text": "A"}}}, "empty id"},
		"длинный текст":       {map[string]any{"enabled": true, "items": []map[string]any{{"id": "a", "text": long}}}, "200"},
		"31 пункт":            {map[string]any{"enabled": true, "items": many}, "30"},
		"плохой режим":        {map[string]any{"enabled": true, "mode": "strict", "items": one}, "mode"},
		"недопустимый id":     {map[string]any{"enabled": true, "items": []map[string]any{{"id": "Bad Id", "text": "A"}}}, "item id"},
		"включён без пунктов": {map[string]any{"enabled": true, "items": []any{}}, "no items"},
	} {
		body := string(call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": c.cfg}, 400))
		if !strings.Contains(body, c.want) {
			t.Errorf("%s: ответ %s, ждали %q", name, body, c.want)
		}
	}
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_nope": map[string]any{"enabled": false}}, 400)
	call(t, srv, "PUT", "/api/projects/nope/checklists", map[string]any{"cf_dod": map[string]any{"enabled": false}}, 404)
	// Ничего не записалось.
	var cl map[string]ChecklistView
	json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200), &cl)
	if cl["cf_dod"].Enabled || len(cl["cf_dod"].Items) != 0 {
		t.Fatalf("отказанный PUT записался: %+v", cl["cf_dod"])
	}
}

func TestChecklistMCP(t *testing.T) {
	_, srv := checklistBoard(t)
	id := newTaskIn(t, srv, "alpha")
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn", "items": dodItems}}, 200)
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
	if !wf.Checklists["cf_dod"].Enabled || wf.Checklists["cf_dod"].Mode != "warn" || wf.Checklists["cf_dor"].Enabled || len(wf.Checklists["cf_dod"].Items) != 2 {
		t.Fatalf("get_workflow: %s", txt)
	}
	if txt, bad = tool("update_task", map[string]any{"id": id, "author": "claude-dev", "check": map[string][]string{"cf_dod": {"tests"}}}); bad {
		t.Fatal(txt)
	}
	txt, _ = tool("get_task", map[string]any{"id": id})
	var d struct {
		Fields map[string]*ChecklistBlock `json:"fields"`
	}
	json.Unmarshal([]byte(txt), &d)
	b := d.Fields["cf_dod"]
	if b == nil || b.Progress.Done != 1 || !b.Items[0].Done || b.Items[0].By != "claude-dev" || !strings.Contains(txt, "Done: ☑ Tests green") {
		t.Fatalf("get_task: %s", txt)
	}
	if txt, bad = tool("update_task", map[string]any{"id": id, "author": "claude-dev", "uncheck": map[string][]string{"cf_dod": {"tests"}}}); bad {
		t.Fatal(txt)
	}
	if b := blockOf(t, srv, id, "cf_dod"); b.Progress.Done != 0 {
		t.Fatalf("uncheck: %+v", b)
	}
	if txt, bad = tool("update_task", map[string]any{"id": id, "author": "claude-dev", "check": map[string][]string{"cf_dor": {"x"}}}); !bad {
		t.Fatalf("check выключенного списка принят: %s", txt)
	}
	if txt, bad = tool("get_workflow", map[string]any{"project": "beta"}); bad || !strings.Contains(txt, `"checklists"`) {
		t.Fatalf("get_workflow beta: %s", txt)
	}
	{
		tid := newTaskIn(t, srv, "beta")
		if txt, bad = tool("update_task", map[string]any{"id": tid, "author": "claude-dev", "check": map[string][]string{"cf_dod": {"tests"}}}); !bad {
			t.Fatalf("check в проекте с выключенными списками принят: %s", txt)
		}
		if txt, _ = tool("get_task", map[string]any{"id": tid}); strings.Contains(txt, `"fields"`) {
			t.Fatalf("блок в проекте без списков: %s", txt)
		}
	}
	// Проект без списков: get_workflow показывает enabled:false.
	txt, _ = tool("get_workflow", map[string]any{"project": "beta"})
	json.Unmarshal([]byte(txt), &wf)
	if wf.Checklists["cf_dod"].Enabled || wf.Checklists["cf_dor"].Enabled {
		t.Fatalf("beta: %s", txt)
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
	if _, err := s.db.Exec(`DROP TABLE fields; ALTER TABLE tasks DROP COLUMN custom; PRAGMA user_version = 26`); err != nil {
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

// Удаление проекта чистит его настройку: новый проект с тем же ключом стартует с выключенными списками.
func TestChecklistDroppedWithProject(t *testing.T) {
	st, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{
		"cf_dor": map[string]any{"enabled": true, "mode": "warn", "items": dodItems},
		"cf_dod": map[string]any{"enabled": true, "mode": "block", "items": dodItems},
	}, 200)
	call(t, srv, "PUT", "/api/projects/beta/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "items": dodItems}}, 200)
	if err := st.DeleteProject(context.Background(), "alpha", 0, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), ProjectInput{Key: "alpha", Author: "t"}); err != nil {
		t.Fatal(err)
	}
	var cl map[string]ChecklistView
	json.Unmarshal(call(t, srv, "GET", "/api/projects/alpha/checklists", nil, 200), &cl)
	if cl["cf_dor"].Enabled || cl["cf_dod"].Enabled || cl["cf_dod"].Mode != "none" || len(cl["cf_dod"].Items) != 0 {
		t.Fatalf("настройка пережила удаление проекта: %+v", cl)
	}
	json.Unmarshal(call(t, srv, "GET", "/api/projects/beta/checklists", nil, 200), &cl)
	if !cl["cf_dod"].Enabled {
		t.Fatal("настройка чужого проекта потеряна")
	}
}

// Незнакомые ключи записи проекта в fields.config переживают правку.
func TestChecklistKeepsUnknownKeys(t *testing.T) {
	st, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "items": dodItems}}, 200)
	if _, err := st.db.Exec(`UPDATE fields SET config = ? WHERE key = 'cf_dod'`,
		`{"projects":{"alpha":{"enabled":true,"mode":"none","items":[{"id":"tests","text":"T","required":true}],"future":7}},"x":1}`); err != nil {
		t.Fatal(err)
	}
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn", "items": dodItems}}, 200)
	var cfg string
	st.db.QueryRow(`SELECT config FROM fields WHERE key = 'cf_dod'`).Scan(&cfg)
	if !strings.Contains(cfg, `"future"`) || !strings.Contains(cfg, `"x"`) || !strings.Contains(cfg, `"warn"`) {
		t.Fatalf("config: %s", cfg)
	}
}
