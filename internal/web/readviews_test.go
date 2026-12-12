package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/store"
)

// Карточка с отчётами трёх ролей: dev, review (два), qa и шум от ведущего.
func newViewFixture(t *testing.T) *readFixture {
	t.Helper()
	m := newAdminMCP(t)
	ctx := context.Background()
	task, err := m.st.Create(ctx, store.NewTask{Title: "Ролевая", Project: "infra", Description: strings.Repeat("описание ", 50), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{"claude-dev", "dev-отчёт"}, {"claude-review", "review-1"}, {"claude-dev", "dev-отчёт-2"},
		{"claude-review", "review-2 " + strings.Repeat("я", 5000)}, {"claude-qa", "qa-отчёт"}, {"claude", "ведущий"},
	} {
		if _, err := m.st.Comment(ctx, task.ID, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	return &readFixture{m: m, id: task.ID, key: task.Key}
}

func viewHeads(out map[string]any) []string {
	var r []string
	for _, e := range logOf(out) {
		r = append(r, strings.Fields(e.(map[string]any)["text"].(string))[0])
	}
	return r
}

func TestGetTaskViews(t *testing.T) {
	f := newViewFixture(t)
	type want struct {
		log        []string
		hasDesc    bool
		hasRels    bool
		wantAbsent []string
	}
	// Журнал — в хронологическом порядке: review-2 раньше qa-отчёт.
	cases := map[string]want{
		"brief":  {[]string{"ведущий"}, false, false, []string{"description", "relations", "worklog"}},
		"dev":    {[]string{"review-2", "qa-отчёт"}, true, true, []string{"worklog", "watchers"}},
		"review": {[]string{"dev-отчёт-2"}, true, false, []string{"relations"}},
		"qa":     {[]string{"dev-отчёт-2", "review-2"}, true, false, nil},
	}
	for view, c := range cases {
		out := f.get(map[string]any{"view": view})
		if got := strings.Join(viewHeads(out), ","); got != strings.Join(c.log, ",") {
			t.Errorf("%s: журнал %q, ждали %q", view, got, strings.Join(c.log, ","))
		}
		if _, ok := out["description"]; ok != c.hasDesc {
			t.Errorf("%s: description есть=%v", view, ok)
		}
		if _, ok := out["relations"]; ok != c.hasRels {
			t.Errorf("%s: relations есть=%v", view, ok)
		}
		for _, k := range c.wantAbsent {
			if _, ok := out[k]; ok {
				t.Errorf("%s: лишнее поле %s", view, k)
			}
		}
		if out["key"] != f.key || out["status"] == nil || out["log_total"] == nil {
			t.Errorf("%s: нет key/status/log_total: %v", view, out)
		}
	}
	// Длинный отчёт режется и помечается; описание у dev — целое.
	out := f.get(map[string]any{"view": "dev"})
	e := logOf(out)[0].(map[string]any)
	if e["truncated"] != true || len([]rune(e["text"].(string))) != 4000 {
		t.Errorf("отчёт не обрезан по comment_max: %v", e["truncated"])
	}
	if out["truncated"] != nil || len([]rune(out["description"].(string))) < 400 {
		t.Errorf("описание dev обрезано")
	}
}

func TestGetTaskViewRefinedByFields(t *testing.T) {
	f := newViewFixture(t)
	out := f.get(map[string]any{"view": "dev", "fields": []string{"status"}})
	if _, ok := out["description"]; ok {
		t.Fatal("fields не заменили набор view")
	}
	if len(logOf(out)) != 2 { // журнал от view остаётся
		t.Fatalf("журнал: %v", logOf(out))
	}
	out = f.get(map[string]any{"view": "review", "comments": 1, "max_text": 10})
	if got := viewHeads(out); len(got) != 1 || got[0] != "ведущий" {
		t.Fatalf("явный comments заменяет отчёты view: %v", got)
	}
	if out["description"] == nil || out["truncated"] != true {
		t.Fatalf("max_text не применился к description: %v", out["truncated"])
	}
}

func TestGetTaskUnknownView(t *testing.T) {
	f := newViewFixture(t)
	txt := f.m.refused("get_task", map[string]any{"id": f.key, "view": "nope"}, `"nope"`)
	for _, v := range []string{"brief", "dev", "review", "qa"} {
		if !strings.Contains(txt, v) {
			t.Errorf("в ошибке нет %q: %s", v, txt)
		}
	}
}

func TestRESTViewAndDefault(t *testing.T) {
	f := newViewFixture(t)
	h, err := NewHandler(f.m.st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	d, _ := f.m.st.Detail(context.Background(), f.id)
	want, _ := json.Marshal(d)
	if got := call(t, ts, "GET", "/api/tasks/"+f.key, nil, 200); strings.TrimSpace(string(got)) != string(want) {
		t.Fatal("REST без view изменился")
	}
	var m map[string]any
	json.Unmarshal(call(t, ts, "GET", "/api/tasks/"+f.key+"?view=qa", nil, 200), &m)
	if got := strings.Join(viewHeads(m), ","); got != "dev-отчёт-2,review-2" {
		t.Fatalf("REST view=qa: %s", got)
	}
	call(t, ts, "GET", "/api/tasks/"+f.key+"?view=nope", nil, 400)
}

func TestAuthorHasRole(t *testing.T) {
	for a, want := range map[string]bool{"claude-dev": true, "Claude-Dev": true, "claude-dev-2": true, "claude-developer": false, "dev": false, "claude": false} {
		if view.AuthorHasRole(a, "dev") != want {
			t.Errorf("%s: ждали %v", a, want)
		}
	}
}
