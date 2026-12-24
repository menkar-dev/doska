package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

type readFixture struct {
	m   *adminMCP
	id  int64
	key string
	rt  []string // тексты комментариев по порядку
}

func newReadFixture(t *testing.T) *readFixture {
	t.Helper()
	m := newAdminMCP(t)
	ctx := context.Background()
	task, err := m.st.Create(ctx, store.NewTask{Title: "Читаемая", Project: "infra", Description: strings.Repeat("описание ", 50), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	f := &readFixture{m: m, id: task.ID, key: task.Key}
	for i := 1; i <= 4; i++ {
		txt := fmt.Sprintf("комментарий %d %s", i, strings.Repeat("я", 100))
		if _, err := m.st.Comment(ctx, task.ID, "claude", txt); err != nil {
			t.Fatal(err)
		}
		f.rt = append(f.rt, txt)
	}
	return f
}

func (f *readFixture) get(args map[string]any) map[string]any {
	f.m.t.Helper()
	args["id"] = f.key
	var out map[string]any
	if err := json.Unmarshal([]byte(f.m.ok("get_task", args)), &out); err != nil {
		f.m.t.Fatal(err)
	}
	return out
}

func logOf(out map[string]any) []any {
	l, _ := out["log"].([]any)
	return l
}

func TestGetTaskLeanByDefault(t *testing.T) {
	f := newReadFixture(t)
	out := f.get(map[string]any{})
	if _, ok := out["log"]; ok {
		t.Fatalf("журнал в ответе по умолчанию: %v", out["log"])
	}
	if n, _ := out["log_total"].(float64); n < 5 {
		t.Fatalf("log_total = %v", out["log_total"])
	}
	if out["description"] == "" || out["truncated"] != nil {
		t.Fatalf("описание должно быть целым: %v", out["truncated"])
	}
}

func TestGetTaskVerboseIsFormerResponse(t *testing.T) {
	f := newReadFixture(t)
	d, err := f.m.st.Detail(context.Background(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(service.NewTaskDetailDTO(d), "", "  ")
	got := f.m.ok("get_task", map[string]any{"id": f.key, "verbose": true})
	if got != string(want) {
		t.Fatalf("verbose отличается от прежнего ответа:\n%s\n---\n%s", got, want)
	}
}

func TestGetTaskCommentsN(t *testing.T) {
	f := newReadFixture(t)
	out := f.get(map[string]any{"comments": 2})
	l := logOf(out)
	if len(l) != 2 {
		t.Fatalf("записей %d, ждали 2: %v", len(l), l)
	}
	if l[1].(map[string]any)["text"] != f.rt[3] || l[0].(map[string]any)["text"] != f.rt[2] {
		t.Fatalf("не последние комментарии: %v", l)
	}
	if out["log_total"] == nil {
		t.Fatal("нет log_total при урезанном журнале")
	}
	// События — только по log_kinds.
	all := logOf(f.get(map[string]any{"comments": 100, "log_kinds": []string{"all"}}))
	onlyC := logOf(f.get(map[string]any{"comments": 100}))
	if len(onlyC) != 4 || len(all) <= 4 {
		t.Fatalf("comment-only %d, all %d", len(onlyC), len(all))
	}
	if ev := logOf(f.get(map[string]any{"comments": 100, "log_kinds": []string{"event"}})); len(ev) != len(all)-4 {
		t.Fatalf("events %d", len(ev))
	}
}

func TestGetTaskMaxText(t *testing.T) {
	f := newReadFixture(t)
	out := f.get(map[string]any{"comments": 1, "max_text": 20})
	if r := []rune(out["description"].(string)); len(r) != 20 || out["truncated"] != true {
		t.Fatalf("description: %d символов, truncated=%v", len(r), out["truncated"])
	}
	e := logOf(out)[0].(map[string]any)
	if len([]rune(e["text"].(string))) != 20 || e["truncated"] != true {
		t.Fatalf("комментарий не обрезан: %v", e)
	}
	// Короткий текст не помечается.
	out = f.get(map[string]any{"comments": 1, "max_text": 100000})
	if out["truncated"] != nil || logOf(out)[0].(map[string]any)["truncated"] != nil {
		t.Fatal("целый текст помечен как обрезанный")
	}
}

func TestGetTaskFields(t *testing.T) {
	f := newReadFixture(t)
	out := f.get(map[string]any{"fields": []string{"status", "assignee"}})
	if len(out) > 4 { // key, status, assignee, log_total
		t.Fatalf("лишние поля: %v", out)
	}
	if out["key"] != f.key || out["status"] == nil {
		t.Fatalf("нет ключа или статуса: %v", out)
	}
	if _, ok := out["description"]; ok {
		t.Fatal("description просочилось")
	}
	// "log" в fields без comments — хвост из пяти.
	out = f.get(map[string]any{"fields": []string{"log"}})
	if len(logOf(out)) != 4 { // комментариев всего четыре
		t.Fatalf("log: %v", out)
	}
	// Вложенное поле из Task и из TaskDetail допустимо.
	f.get(map[string]any{"fields": []string{"relations", "allowed_statuses", "worklog"}})
}

func TestGetTaskUnknownField(t *testing.T) {
	f := newReadFixture(t)
	txt := f.m.refused("get_task", map[string]any{"id": f.key, "fields": []string{"status", "nope"}}, `"nope"`)
	for _, want := range []string{"allowed:", "description", "status"} {
		if !strings.Contains(txt, want) {
			t.Errorf("в ошибке нет %q: %s", want, txt)
		}
	}
	f.m.refused("get_task", map[string]any{"id": f.key, "log_kinds": []string{"x"}}, "log_kinds")
	f.m.refused("get_task", map[string]any{"id": f.key, "comments": -1}, "comments")
}

func TestGetTaskArchivedProject(t *testing.T) {
	f := newReadFixture(t)
	if _, err := f.m.st.ArchiveProject(context.Background(), "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	out := f.get(map[string]any{"fields": []string{"title", "project_archived"}, "comments": 1})
	if out["title"] != "Читаемая" || out["project_archived"] != true || len(logOf(out)) != 1 {
		t.Fatalf("архивный проект читается с проекцией: %v", out)
	}
}

func TestListAndSearchFields(t *testing.T) {
	f := newReadFixture(t)
	var out struct{ Tasks []map[string]any }
	if err := json.Unmarshal([]byte(f.m.ok("list_tasks", map[string]any{"fields": []string{"title", "status"}})), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Tasks) != 1 || len(out.Tasks[0]) != 3 || out.Tasks[0]["key"] != f.key {
		t.Fatalf("list_tasks: %v", out.Tasks)
	}
	out.Tasks = nil
	json.Unmarshal([]byte(f.m.ok("search_tasks", map[string]any{"jql": "project = infra", "fields": []string{"title"}})), &out)
	if len(out.Tasks) != 1 || len(out.Tasks[0]) != 2 {
		t.Fatalf("search_tasks: %v", out.Tasks)
	}
	f.m.refused("list_tasks", map[string]any{"fields": []string{"description"}}, "allowed:") // у compact описания нет
	f.m.refused("search_tasks", map[string]any{"jql": "project = infra", "fields": []string{"zzz"}}, "allowed:")
}

// REST без параметров — прежние ответы; параметры работают только по запросу.
func TestRESTReadDefaultsUnchanged(t *testing.T) {
	f := newReadFixture(t)
	h, err := newEnrollingHandler(f.m.st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	d, _ := f.m.st.Detail(context.Background(), f.id)
	want, _ := json.Marshal(service.NewTaskDetailDTO(d))
	got := call(t, ts, "GET", "/api/tasks/"+f.key, nil, 200)
	if strings.TrimSpace(string(got)) != string(want) {
		t.Fatalf("REST get изменился:\n%s\n%s", got, want)
	}
	var m map[string]any
	json.Unmarshal(call(t, ts, "GET", "/api/tasks/"+f.key+"?fields=title&comments=1&max_text=5", nil, 200), &m)
	if len(logOf(m)) != 1 || m["title"] != "Читаемая" || m["description"] != nil {
		t.Fatalf("параметры REST: %v", m)
	}
	var list struct {
		Tasks []map[string]any `json:"items"`
	}
	json.Unmarshal(call(t, ts, "GET", "/api/tasks?fields=title", nil, 200), &list)
	if len(list.Tasks) != 1 || len(list.Tasks[0]) != 2 {
		t.Fatalf("список с fields: %v", list.Tasks)
	}
	json.Unmarshal(call(t, ts, "GET", "/api/search?jql=project%3Dinfra&fields=title", nil, 200), &list)
	if len(list.Tasks) != 1 || len(list.Tasks[0]) != 2 {
		t.Fatalf("поиск с fields: %v", list.Tasks)
	}
	json.Unmarshal(call(t, ts, "GET", "/api/tasks?fields=title&max_text=1", nil, 200), &list)
	if len(list.Tasks) != 1 || list.Tasks[0]["truncated"] != nil {
		t.Fatalf("truncated без description: %v", list.Tasks)
	}
	call(t, ts, "GET", "/api/tasks/"+f.key+"?fields=nope", nil, 400)
	call(t, ts, "GET", "/api/tasks?max_text=x", nil, 400)
	call(t, ts, "GET", "/api/tasks?view=dev", nil, 400)
}

// Права: проекция не обходит скрытие чужих проектов.
func TestRESTReadProjectionRespectsAccess(t *testing.T) {
	w, _ := accessSetup(t)
	tKey, dKey := fmt.Sprint(w.tID), fmt.Sprint(w.dID)
	w.a.want(t, "GET", "/api/tasks/"+tKey+"?fields=title", nil, 404)
	w.b.want(t, "GET", "/api/tasks/"+dKey+"?comments=5", nil, 404)
	out := w.a.want(t, "GET", "/api/tasks?fields=title", nil, 200)
	if strings.Contains(string(out), "secret-t") || !strings.Contains(string(out), "secret-d") {
		t.Fatalf("список с проекцией: %s", out)
	}
	if out := w.b.want(t, "GET", "/api/search?jql=text~secret&fields=title", nil, 200); strings.Contains(string(out), "secret-d") {
		t.Fatalf("поиск с проекцией: %s", out)
	}
}
