package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Связи, комментарии, учёт времени и вложения по REST и MCP: удачи, отказы, права, эффекты (журнал, уведомления,
// упоминания). Ответы на en и ru и дамп таблиц — байт в байт.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run 'TestSocialCorpus|TestSocialRightsCorpus' (на SQLite и с -tags pg).

var socialTables = []struct{ name, order string }{
	{"tasks", "id"},
	{"task_links", "kind, src, dst"},
	{"entries", "id"},
	{"entry_revisions", "id"},
	{"worklogs", "id"},
	{"attachments", "id"},
	{"notifications", "id"},
	{"watchers", "task_id, who"},
}

func compareSocialGolden(t *testing.T, name, res string) {
	t.Helper()
	gold := filepath.Join("testdata", "golden_"+name+"_"+scenarioBackend+".txt")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(gold, []byte(res), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(gold)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != res {
		os.WriteFile(gold+".got", []byte(res), 0o644)
		t.Fatalf("%s разошлись с эталоном (см. %s.got)", name, gold)
	}
}

func dumpSocial(t *testing.T, st *store.Store, out *strings.Builder) {
	t.Helper()
	for _, tb := range socialTables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
}

func TestSocialCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	files, err := store.NewFiles(t.TempDir(), 2048, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	files.Total = 4000
	st.Files = files
	for _, p := range []string{"infra", "old"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: p, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: usersToken})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })

	// Все записи — по токену агента: права «своё/чужое/владельца» без администратора интерфейса.
	var out strings.Builder
	type obj struct {
		ID int64 `json:"id"`
	}
	rest := func(name, method, path string, body any, lang string) []byte {
		t.Helper()
		fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+usersToken)
		if lang == "ru" {
			req.AddCookie(&http.Cookie{Name: langCookie, Value: "ru"})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
		return raw
	}
	both := func(name, method, path string, body any) {
		t.Helper()
		rest(name, method, path, body, "en")
		rest(name, method, path, body, "ru")
	}
	upload := func(name string, task int64, fname string, body []byte, author string, lang string) []byte {
		t.Helper()
		fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
		path := fmt.Sprintf("/api/tasks/%d/attachments?author=%s", task, url.QueryEscape(author))
		req, _ := http.NewRequest("POST", srv.URL+path, bytes.NewReader(body))
		if fname != "" {
			req.Header.Set("X-Filename", url.PathEscape(fname))
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Authorization", "Bearer "+usersToken)
		if lang == "ru" {
			req.AddCookie(&http.Cookie{Name: langCookie, Value: "ru"})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(&out, "-- POST %s %d\n%s\n", path, resp.StatusCode, raw)
		return raw
	}
	uploadBoth := func(name string, task int64, fname string, body []byte, author string) {
		t.Helper()
		upload(name, task, fname, body, author, "en")
		upload(name, task, fname, body, author, "ru")
	}
	mcp := func(name, tool string, args map[string]any, lang string) []byte {
		t.Helper()
		fmt.Fprintf(&out, "## mcp %s [%s]\n", name, lang)
		a := map[string]any{"author": "claude-dev"}
		for k, v := range args {
			a[k] = v
		}
		if a["author"] == nil {
			delete(a, "author")
		}
		if lang == "ru" {
			a["lang"] = "ru"
		}
		txt, isErr := toolText(t, mcpAuth(t, srv, "tools/call", map[string]any{"name": tool, "arguments": a}))
		fmt.Fprintf(&out, "-- mcp %s err=%v\n%s\n", tool, isErr, txt)
		return []byte(txt)
	}
	mcpBoth := func(name, tool string, args map[string]any) {
		t.Helper()
		mcp(name, tool, args, "en")
		mcp(name, tool, args, "ru")
	}
	with := func(m map[string]any) map[string]any {
		m["author"] = "claude-dev"
		return m
	}
	mk := func(project, title string, extra map[string]any) int64 {
		t.Helper()
		body := with(map[string]any{"title": title, "project": project})
		for k, v := range extra {
			body[k] = v
		}
		var o obj
		json.Unmarshal(callAuth(t, srv, "POST", "/api/tasks", body, 201), &o)
		return o.ID
	}
	patch := func(id int64, body map[string]any) {
		t.Helper()
		callAuth(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", id), with(body), 200)
	}
	idOf := func(raw []byte) int64 {
		var o obj
		json.Unmarshal(raw, &o)
		return o.ID
	}
	lk := func(id int64) string { return fmt.Sprintf("/api/tasks/%d/links", id) }
	unlk := func(id int64, typ string, to any) string {
		return fmt.Sprintf("/api/tasks/%d/links?type=%s&to=%v&author=claude-dev", id, typ, to)
	}

	// Задачи: обычные, эпики, подзадача, закрытая и задача архивного проекта.
	a := mk("infra", "Первая", map[string]any{"assignee": "claude-qa"})
	b := mk("infra", "Вторая", nil)
	c := mk("infra", "Третья", nil)
	d := mk("infra", "Четвёртая", nil)
	e := mk("infra", "Пятая", nil)
	f := mk("infra", "Шестая", map[string]any{"estimate_hours": 8, "assignee": "claude-ba"})
	g := mk("infra", "Седьмая", map[string]any{"estimate_hours": 2})
	ep := mk("infra", "Эпик", map[string]any{"type": "epic"})
	ep2 := mk("infra", "Второй эпик", map[string]any{"type": "epic"})
	sub := mk("infra", "Подзадача", map[string]any{"type": "subtask"})
	sub2 := mk("infra", "Ещё подзадача", map[string]any{"type": "subtask"})
	old := mk("old", "В архиве", map[string]any{"estimate_hours": 4})
	oldB := mk("old", "Соседка в архиве", nil)
	callAuth(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/watch", c), map[string]any{"author": "claude-ba"}, 200)

	// Связи: каждый тип, дубль, обратные имена, отказы.
	rest("link blocks", "POST", lk(a), with(map[string]any{"type": "blocks", "to": b}), "en")
	rest("link blocks dup", "POST", lk(a)+"?short=1", with(map[string]any{"type": "blocks", "to": b}), "en")
	rest("link blocks short", "POST", lk(a)+"?short=1", with(map[string]any{"type": "blocks", "to": c}), "en")
	both("link cycle direct", "POST", lk(b), with(map[string]any{"type": "blocks", "to": a}))
	both("link cycle by blocked_by", "POST", lk(a), with(map[string]any{"type": "blocked_by", "to": b}))
	rest("link chain", "POST", lk(c), with(map[string]any{"type": "blocks", "to": d}), "en")
	both("link cycle long", "POST", lk(d), with(map[string]any{"type": "blocks", "to": a}))
	rest("link blocked_by", "POST", lk(e), with(map[string]any{"type": "blocked_by", "to": d}), "en")
	both("link self", "POST", lk(a), with(map[string]any{"type": "blocks", "to": a}))
	both("link bad type", "POST", lk(a), with(map[string]any{"type": "friends", "to": b}))
	both("link empty type", "POST", lk(a), with(map[string]any{"to": b}))
	both("link need to", "POST", lk(a), with(map[string]any{"type": "blocks"}))
	both("link unknown to", "POST", lk(a), with(map[string]any{"type": "blocks", "to": "NOPE-9"}))
	both("link unknown task", "POST", lk(99999), with(map[string]any{"type": "blocks", "to": a}))
	both("link unknown id", "POST", lk(a), with(map[string]any{"type": "blocks", "to": 99999}))
	rest("link relates", "POST", lk(b), with(map[string]any{"type": "relates_to", "to": a}), "en")
	rest("link relates reversed dup", "POST", lk(a), with(map[string]any{"type": "related", "to": b}), "en")
	rest("link duplicates", "POST", lk(d), with(map[string]any{"type": "duplicates", "to": e}), "en")
	both("link mutual duplicate", "POST", lk(e), with(map[string]any{"type": "duplicates", "to": d}))
	both("link mutual duplicated_by", "POST", lk(d), with(map[string]any{"type": "duplicated_by", "to": e}))
	rest("link duplicated_by", "POST", lk(c), with(map[string]any{"type": "duplicated_by", "to": e}), "en")

	// Иерархия: родитель один, циклы, правила типов.
	rest("link parent_of", "POST", lk(ep), with(map[string]any{"type": "parent_of", "to": a}), "en")
	rest("link subtask_of", "POST", lk(b), with(map[string]any{"type": "subtask_of", "to": ep}), "en")
	both("link second parent", "POST", lk(ep2), with(map[string]any{"type": "parent_of", "to": a}))
	both("link second parent by subtask_of", "POST", lk(a), with(map[string]any{"type": "subtask_of", "to": ep2}))
	both("link hierarchy cycle", "POST", lk(a), with(map[string]any{"type": "parent_of", "to": ep}))
	rest("link task parent", "POST", lk(c), with(map[string]any{"type": "parent_of", "to": sub}), "en")
	both("link subtask under epic", "POST", lk(ep), with(map[string]any{"type": "parent_of", "to": sub2}))
	both("link subtask has children", "POST", lk(sub), with(map[string]any{"type": "parent_of", "to": sub2}))
	both("link epic under task", "POST", lk(d), with(map[string]any{"type": "parent_of", "to": ep2}))
	both("link epic under epic", "POST", lk(ep), with(map[string]any{"type": "parent_of", "to": ep2}))
	rest("link epic with subtasks", "POST", lk(d), with(map[string]any{"type": "parent_of", "to": sub2}), "en")
	both("link epic becomes child", "POST", lk(d), with(map[string]any{"type": "parent_of", "to": ep}))
	mcpBoth("mcp link ok", "link_tasks", map[string]any{"from": f, "to": g, "type": "blocks"})
	mcpBoth("mcp link verbose", "link_tasks", map[string]any{"from": g, "to": a, "type": "relates_to", "verbose": true})
	mcpBoth("mcp link cycle", "link_tasks", map[string]any{"from": g, "to": f, "type": "blocks"})
	mcpBoth("mcp link self", "link_tasks", map[string]any{"from": g, "to": g, "type": "blocks"})
	mcpBoth("mcp link bad type", "link_tasks", map[string]any{"from": g, "to": f, "type": "nope"})
	mcpBoth("mcp link unknown", "link_tasks", map[string]any{"from": g, "to": 99999, "type": "blocks"})

	// Создание и правка с родителем и блокером идут тем же правилом связей.
	created := idOf(callAuth(t, srv, "POST", "/api/tasks", with(map[string]any{"title": "С родителем", "project": "infra", "parent": ep2, "blocked_by": []int64{g}}), 201))
	rest("create dangling parent", "POST", "/api/tasks", with(map[string]any{"title": "Дубль", "project": "infra", "parent": ep, "type": "epic"}), "en")
	patch(created, map[string]any{"parent": fmt.Sprint(ep)})
	rest("update parent cycle", "PATCH", fmt.Sprintf("/api/tasks/%d", ep), with(map[string]any{"parent": fmt.Sprint(created)}), "en")
	patch(created, map[string]any{"parent": ""})

	// Снятие: найденная и ненайденная связь, последний блокер, закрытый блокер.
	both("unlink bad type", "DELETE", unlk(a, "friends", b), nil)
	both("unlink absent", "DELETE", unlk(a, "blocks", e), nil)
	both("unlink unknown to", "DELETE", unlk(a, "blocks", 99999), nil)
	rest("unlink blocks keeps other blocker", "DELETE", unlk(a, "blocks", b), nil, "en")
	rest("unlink blocked_by last blocker", "DELETE", unlk(e, "blocked_by", d), nil, "en")
	rest("unlink relates reversed", "DELETE", unlk(a, "relates_to", b), nil, "en")
	rest("unlink parent", "DELETE", unlk(ep, "parent_of", a), nil, "en")
	for _, st := range []string{"in_progress", "review", "qa", "done"} {
		patch(c, map[string]any{"status": st})
	}
	rest("unlink closed blocker", "DELETE", unlk(c, "blocks", d), nil, "en")
	mcpBoth("mcp unlink absent", "unlink_tasks", map[string]any{"from": f, "to": a, "type": "blocks"})
	mcp("mcp unlink ok", "unlink_tasks", map[string]any{"from": f, "to": g, "type": "blocks"}, "en")

	// Комментарии: создание, упоминания, правка со своей ревизией, удаление.
	if _, err := st.Comment(ctx, g, store.Owner(), "слово владельца"); err != nil {
		t.Fatal(err)
	}
	rest("comment ok", "POST", fmt.Sprintf("/api/tasks/%d/comments", a), with(map[string]any{"text": "готово, @claude-qa и @claude-ba, @владелец, @неизвестный"}), "en")
	rest("comment short", "POST", fmt.Sprintf("/api/tasks/%d/comments?short=1", a), with(map[string]any{"text": "коротко `@claude-qa`"}), "en")
	both("comment empty", "POST", fmt.Sprintf("/api/tasks/%d/comments", a), with(map[string]any{"text": "   "}))
	both("comment too long", "POST", fmt.Sprintf("/api/tasks/%d/comments", a), with(map[string]any{"text": strings.Repeat("я", 40000)}))
	both("comment unknown task", "POST", "/api/tasks/99999/comments", with(map[string]any{"text": "x"}))
	cm := idOf(callAuth(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/comments", e), with(map[string]any{"text": "первый вариант @claude-qa"}), 201))
	foreign := idOf(callAuth(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/comments", e), map[string]any{"text": "чужой", "author": "claude-qa"}, 201))
	oc, err := st.Comment(ctx, e, store.Owner(), "владельца")
	if err != nil {
		t.Fatal(err)
	}
	ownersC := oc.ID
	var event int64
	st.DB.QueryRow(`SELECT MIN(id) FROM entries WHERE kind = 'event'`).Scan(&event)
	cp := func(id int64) string { return fmt.Sprintf("/api/comments/%d", id) }
	rest("comment edit", "PATCH", cp(cm), with(map[string]any{"text": "второй вариант @claude-qa @claude-ba"}), "en")
	rest("comment edit same text", "PATCH", cp(cm), with(map[string]any{"text": "второй вариант @claude-qa @claude-ba"}), "en")
	both("comment edit empty", "PATCH", cp(cm), with(map[string]any{"text": ""}))
	both("comment edit too long", "PATCH", cp(cm), with(map[string]any{"text": strings.Repeat("я", 40000)}))
	both("comment edit other", "PATCH", cp(foreign), with(map[string]any{"text": "подмена"}))
	both("comment edit owners", "PATCH", cp(ownersC), with(map[string]any{"text": "подмена"}))
	both("comment edit event", "PATCH", cp(event), with(map[string]any{"text": "подмена"}))
	both("comment edit unknown", "PATCH", cp(99999), with(map[string]any{"text": "x"}))
	both("comment history", "GET", cp(cm)+"/history", nil)
	both("comment history event", "GET", cp(event)+"/history", nil)
	both("comment purge by token", "DELETE", cp(cm)+"/history", nil)
	both("comment delete other", "DELETE", cp(foreign)+"?author=claude-dev", nil)
	both("comment delete owners", "DELETE", cp(ownersC)+"?author=claude-dev", nil)
	both("comment delete event", "DELETE", cp(event)+"?author=claude-dev", nil)
	both("comment delete unknown", "DELETE", cp(99999)+"?author=claude-dev", nil)
	rest("comment delete own", "DELETE", cp(cm)+"?author=claude-dev", nil, "en")
	both("comment delete twice", "DELETE", cp(cm)+"?author=claude-dev", nil)
	both("comment edit deleted", "PATCH", cp(cm), with(map[string]any{"text": "ещё"}))
	both("comment history deleted", "GET", cp(cm)+"/history", nil)
	mcpc := idOf(mcp("mcp comment", "add_comment", map[string]any{"id": e, "text": "из MCP @claude-ba", "verbose": true}, "en"))
	mcp("mcp comment short", "add_comment", map[string]any{"id": e, "text": "коротко"}, "en")
	mcpBoth("mcp comment empty", "add_comment", map[string]any{"id": e, "text": " "})
	mcpBoth("mcp comment unknown", "add_comment", map[string]any{"id": 99999, "text": "x"})
	mcp("mcp edit", "edit_comment", map[string]any{"id": mcpc, "text": "правка из MCP @claude-qa"}, "en")
	mcpBoth("mcp edit other", "edit_comment", map[string]any{"id": foreign, "text": "подмена"})
	mcpBoth("mcp edit event", "edit_comment", map[string]any{"id": event, "text": "подмена"})
	mcpBoth("mcp edit empty", "edit_comment", map[string]any{"id": mcpc, "text": ""})
	mcp("mcp history", "comment_history", map[string]any{"id": mcpc, "author": nil}, "en")
	mcpBoth("mcp delete other", "delete_comment", map[string]any{"id": ownersC})
	mcp("mcp delete own", "delete_comment", map[string]any{"id": mcpc}, "en")
	mcpBoth("mcp delete twice", "delete_comment", map[string]any{"id": mcpc})

	// Время: формы записи, отказы, остаток явный и от оценки, удаление возвращает ровно списанное.
	wl := func(id int64) string { return fmt.Sprintf("/api/tasks/%d/worklog", id) }
	w1 := idOf(rest("worklog time", "POST", wl(f), with(map[string]any{"time": "1h 30m", "comment": "разбор"}), "en"))
	w2 := idOf(rest("worklog hours", "POST", wl(f), with(map[string]any{"hours": 2.5, "day": "2026-11-30"}), "en"))
	w3 := idOf(rest("worklog remaining", "POST", wl(f), with(map[string]any{"time": "30m", "remaining_hours": 3}), "en"))
	w4 := idOf(rest("worklog no estimate", "POST", wl(a), with(map[string]any{"time": "2d"}), "en"))
	rest("worklog over estimate", "POST", wl(g), with(map[string]any{"hours": 3}), "en")
	both("worklog both forms", "POST", wl(f), with(map[string]any{"time": "1h", "hours": 1}))
	both("worklog neither", "POST", wl(f), with(map[string]any{}))
	both("worklog bad time", "POST", wl(f), with(map[string]any{"time": "около часа"}))
	both("worklog zero time", "POST", wl(f), with(map[string]any{"time": "0m"}))
	both("worklog huge time", "POST", wl(f), with(map[string]any{"time": "25h"}))
	both("worklog hours range", "POST", wl(f), with(map[string]any{"hours": 25}))
	both("worklog hours negative", "POST", wl(f), with(map[string]any{"hours": -1}))
	both("worklog hours tiny", "POST", wl(f), with(map[string]any{"hours": 0.0001}))
	both("worklog bad day", "POST", wl(f), with(map[string]any{"time": "1h", "day": "вчера"}))
	both("worklog future day", "POST", wl(f), with(map[string]any{"time": "1h", "day": "2026-12-02"}))
	both("worklog long comment", "POST", wl(f), with(map[string]any{"time": "1h", "comment": strings.Repeat("я", 4001)}))
	both("worklog remaining range", "POST", wl(f), with(map[string]any{"time": "1h", "remaining_hours": -2}))
	both("worklog remaining huge", "POST", wl(f), with(map[string]any{"time": "1h", "remaining_hours": 20000}))
	both("worklog unknown task", "POST", wl(99999), with(map[string]any{"time": "1h"}))
	mcp("mcp worklog", "log_work", map[string]any{"id": g, "time": "15m", "comment": "из MCP"}, "en")
	mcpBoth("mcp worklog bad", "log_work", map[string]any{"id": g, "time": "ничего"})
	mcpBoth("mcp worklog unknown", "log_work", map[string]any{"id": 99999, "time": "1h"})
	ow, err := st.LogWork(ctx, g, store.LogWorkInput{Time: "10m", Author: store.Owner()})
	if err != nil {
		t.Fatal(err)
	}
	ownersW := ow.ID
	wp := func(id int64) string { return fmt.Sprintf("/api/worklog/%d?author=claude-dev", id) }
	both("worklog delete owners", "DELETE", wp(ownersW), nil)
	foreignW := idOf(rest("worklog by other", "POST", wl(g), map[string]any{"time": "5m", "author": "claude-qa"}, "en"))
	both("worklog delete other", "DELETE", wp(foreignW), nil)
	both("worklog delete unknown", "DELETE", wp(99999), nil)
	rest("worklog delete restores explicit remaining", "DELETE", wp(w3), nil, "en")
	rest("worklog delete", "DELETE", wp(w1), nil, "en")
	both("worklog delete twice", "DELETE", wp(w1), nil)
	rest("worklog delete without estimate", "DELETE", wp(w4), nil, "en")
	mcpBoth("mcp delete worklog other", "delete_worklog", map[string]any{"id": foreignW})
	mcp("mcp delete worklog", "delete_worklog", map[string]any{"id": w2}, "en")
	mcpBoth("mcp delete worklog unknown", "delete_worklog", map[string]any{"id": 99999})

	// Вложения: загрузка, повтор содержимого, лимиты, права, удаление.
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 40)...)
	var first obj
	json.Unmarshal(upload("attach text", a, "заметка.txt", []byte("привет"), "claude-dev", "en"), &first)
	var second obj
	json.Unmarshal(upload("attach png", a, "screen.png", png, "claude-dev", "en"), &second)
	upload("attach same content", a, "again.png", png, "claude-dev", "en")
	upload("attach path name", a, `..\..\etc/passwd.txt`, []byte("hosts"), "claude-dev", "en")
	var ownersA obj
	oa, err := st.Attach(ctx, a, "owner.txt", store.Owner(), strings.NewReader("владелец"))
	if err != nil {
		t.Fatal(err)
	}
	ownersA.ID = oa.ID
	var foreignA obj
	json.Unmarshal(upload("attach by other", a, "other.txt", []byte("чужое"), "claude-qa", "en"), &foreignA)
	uploadBoth("attach too large", a, "big.bin", bytes.Repeat([]byte("x"), 2049), "claude-dev")
	uploadBoth("attach empty", a, "empty.txt", nil, "claude-dev")
	uploadBoth("attach no name header", a, "", []byte("x"), "claude-dev")
	uploadBoth("attach dot name", a, ".", []byte("x"), "claude-dev")
	uploadBoth("attach quote name", a, `a"b.txt`, []byte("x"), "claude-dev")
	uploadBoth("attach control name", a, "a\x01b.txt", []byte("x"), "claude-dev")
	uploadBoth("attach long name", a, strings.Repeat("я", 201), []byte("x"), "claude-dev")
	uploadBoth("attach unknown task", 99999, "a.txt", []byte("x"), "claude-dev")
	upload("attach big one", b, "one.bin", bytes.Repeat([]byte("1"), 1500), "claude-dev", "en")
	upload("attach big two", b, "two.bin", bytes.Repeat([]byte("2"), 1500), "claude-dev", "en")
	uploadBoth("attach storage full", b, "three.bin", bytes.Repeat([]byte("3"), 1500), "claude-dev")
	upload("attach known content over quota", b, "copy.bin", bytes.Repeat([]byte("1"), 1500), "claude-dev", "en")
	for i := 0; i < store.AttachPerTask; i++ {
		if _, err := st.DB.Exec(`INSERT INTO attachments(task_id, name, mime, size, sha256, author, created_at) VALUES (?,?,?,?,?,?,?)`,
			d, fmt.Sprintf("f%03d", i), "text/plain", 1, strings.Repeat("0", 64), "seed", "2026-12-01T10:00:00.000Z"); err != nil {
			t.Fatal(err)
		}
	}
	uploadBoth("attach per task limit", d, "last.txt", []byte("last"), "claude-dev")
	if _, err := st.DB.Exec(`DELETE FROM attachments WHERE task_id = ? AND author = 'seed'`, d); err != nil {
		t.Fatal(err)
	}
	ap := func(id int64) string { return fmt.Sprintf("/api/attachments/%d?author=claude-dev", id) }
	both("attach delete other", "DELETE", ap(foreignA.ID), nil)
	both("attach delete owners", "DELETE", ap(ownersA.ID), nil)
	both("attach delete unknown", "DELETE", ap(99999), nil)
	rest("attach delete own", "DELETE", ap(first.ID), nil, "en")
	both("attach delete twice", "DELETE", ap(first.ID), nil)
	mcp("mcp attach text", "attach_file", map[string]any{"task": c, "name": "log.txt", "text": "строка"}, "en")
	mcp("mcp attach base64", "attach_file", map[string]any{"task": c, "name": "pic.png", "content_base64": "iVBORw0KGgo="}, "en")
	mcpBoth("mcp attach both", "attach_file", map[string]any{"task": c, "name": "x", "text": "a", "content_base64": "YQ=="})
	mcpBoth("mcp attach none", "attach_file", map[string]any{"task": c, "name": "x"})
	mcpBoth("mcp attach bad base64", "attach_file", map[string]any{"task": c, "name": "x", "content_base64": "%%%"})
	mcpBoth("mcp attach unknown", "attach_file", map[string]any{"task": 99999, "name": "x", "text": "a"})
	mcpBoth("mcp delete attachment other", "delete_attachment", map[string]any{"id": foreignA.ID})
	mcp("mcp delete attachment", "delete_attachment", map[string]any{"id": second.ID}, "en")
	mcpBoth("mcp delete attachment unknown", "delete_attachment", map[string]any{"id": 99999})
	saved := st.Files
	st.Files = nil
	uploadBoth("attach without directory", a, "a.txt", []byte("x"), "claude-dev")
	st.Files = saved

	// Архивный проект: связи, комментарии, время и вложения.
	own := idOf(rest("archived setup comment", "POST", fmt.Sprintf("/api/tasks/%d/comments", old), with(map[string]any{"text": "до архива"}), "en"))
	var oldAtt obj
	json.Unmarshal(upload("archived setup attach", old, "до.txt", []byte("до"), "claude-dev", "en"), &oldAtt)
	rest("archived setup link", "POST", lk(old), with(map[string]any{"type": "blocks", "to": oldB}), "en")
	rest("archived setup worklog", "POST", wl(old), with(map[string]any{"time": "1h"}), "en")
	var oldW obj
	st.DB.QueryRow(`SELECT MAX(id) FROM worklogs WHERE task_id = ?`, old).Scan(&oldW.ID)
	if _, err := st.ArchiveProject(ctx, "old", true, "test"); err != nil {
		t.Fatal(err)
	}
	both("archived link", "POST", lk(old), with(map[string]any{"type": "relates_to", "to": oldB}))
	both("archived link from live", "POST", lk(a), with(map[string]any{"type": "relates_to", "to": old}))
	both("archived unlink", "DELETE", unlk(old, "blocks", oldB), nil)
	both("archived worklog", "POST", wl(old), with(map[string]any{"time": "1h"}))
	uploadBoth("archived attach", old, "a.txt", []byte("x"), "claude-dev")
	both("archived comment", "POST", fmt.Sprintf("/api/tasks/%d/comments", old), with(map[string]any{"text": "поздно"}))
	rest("archived comment edit", "PATCH", cp(own), with(map[string]any{"text": "правка в архиве"}), "en")
	rest("archived comment delete", "DELETE", cp(own)+"?author=claude-dev", nil, "en")
	both("archived worklog delete", "DELETE", wp(oldW.ID), nil)
	both("archived attach delete", "DELETE", ap(oldAtt.ID), nil)

	dumpSocial(t, st, &out)
	compareSocialGolden(t, "social", stableStamps(stableItemIDs(out.String())))
}

// Права принципала: автор, чужой, администратор (владелец в интерфейсе), участник и наблюдатель, а также не участник.
// Только REST: у MCP принципала нет.
func TestSocialRightsCorpus(t *testing.T) {
	srv, st := usersServer(t)
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	files, err := store.NewFiles(t.TempDir(), 2048, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Files = files
	for _, p := range []string{"doska", "tracker", "ops"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: p, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	mkTask := func(project, title string) int64 {
		task, err := st.Create(ctx, store.NewTask{Title: title, Project: project, Author: "test", Hours: store.PtrF(8)})
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	d1, d2, d3, tr, ops := mkTask("doska", "Доска раз"), mkTask("doska", "Доска два"), mkTask("doska", "Доска три"),
		mkTask("tracker", "Трекер"), mkTask("ops", "Операции")
	ua, _ := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
	ub, _ := st.CreateUser(ctx, store.UserInput{Username: "bob", Password: "bob-password-123"})
	uc, _ := st.CreateUser(ctx, store.UserInput{Username: "carol", Password: "carol-password-1"})
	st.SetMember(ctx, "doska", ua.ID, store.RoleEditor)
	st.SetMember(ctx, "tracker", ua.ID, store.RoleViewer)
	st.SetMember(ctx, "doska", ub.ID, store.RoleViewer)
	st.SetMember(ctx, "tracker", ub.ID, store.RoleEditor)
	st.SetMember(ctx, "doska", uc.ID, store.RoleEditor)
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	bob := mustLogin(t, srv, "bob", "bob-password-123")
	carol := mustLogin(t, srv, "carol", "carol-password-1")
	owner := mustLogin(t, srv, "owner", "owner-password-1")

	var out strings.Builder
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(name string, s *sess, method, path string, body any, hdr map[string]string) []byte {
		t.Helper()
		var first []byte
		for _, lang := range []string{"en", "ru"} {
			fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
			var rd io.Reader
			switch b := body.(type) {
			case nil:
			case []byte:
				rd = bytes.NewReader(b)
			default:
				j, _ := json.Marshal(b)
				rd = bytes.NewReader(j)
			}
			req, _ := http.NewRequest(method, srv.URL+path, rd)
			req.Header.Set("Content-Type", "application/json")
			for k, v := range hdr {
				req.Header.Set(k, v)
			}
			req.AddCookie(s.cookie)
			req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
			resp, err := cl.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
			if first == nil {
				first = raw
			}
		}
		return first
	}
	// Запись, которой нужны номера: берём ответ первого языка (повтор не меняет данных только у отказов).
	once := func(name string, s *sess, method, path string, body any, hdr map[string]string) int64 {
		t.Helper()
		fmt.Fprintf(&out, "## %s [en]\n", name)
		var rd io.Reader
		switch b := body.(type) {
		case nil:
		case []byte:
			rd = bytes.NewReader(b)
		default:
			j, _ := json.Marshal(b)
			rd = bytes.NewReader(j)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		req.AddCookie(s.cookie)
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
		var o struct {
			ID int64 `json:"id"`
		}
		json.Unmarshal(raw, &o)
		return o.ID
	}
	file := func(name string) map[string]string {
		return map[string]string{"X-Filename": url.PathEscape(name), "Content-Type": "application/octet-stream"}
	}
	tk := func(id int64, tail string) string { return fmt.Sprintf("/api/tasks/%d%s", id, tail) }

	// Комментарии: свой, чужой, владельца, чужого проекта.
	ac := once("alice comments", alice, "POST", tk(d1, "/comments"), map[string]any{"text": "от alice @bob @владелец", "author": "alice"}, nil)
	oc := once("owner comments", owner, "POST", tk(d1, "/comments"), map[string]any{"text": "от владельца @alice", "author": "owner"}, nil)
	do("viewer comments", bob, "POST", tk(d1, "/comments"), map[string]any{"text": "наблюдатель", "author": "bob"}, nil)
	do("outsider comments", carol, "POST", tk(tr, "/comments"), map[string]any{"text": "чужой проект", "author": "carol"}, nil)
	do("invisible comments", alice, "POST", tk(ops, "/comments"), map[string]any{"text": "невидимый", "author": "alice"}, nil)
	do("alice edits own", alice, "PATCH", fmt.Sprintf("/api/comments/%d", ac), map[string]any{"text": "правка alice @carol", "author": "alice"}, nil)
	do("alice edits owners", alice, "PATCH", fmt.Sprintf("/api/comments/%d", oc), map[string]any{"text": "подмена", "author": "alice"}, nil)
	do("viewer edits", bob, "PATCH", fmt.Sprintf("/api/comments/%d", ac), map[string]any{"text": "подмена", "author": "bob"}, nil)
	do("colleague edits", carol, "PATCH", fmt.Sprintf("/api/comments/%d", ac), map[string]any{"text": "подмена", "author": "carol"}, nil)
	do("owner edits foreign", owner, "PATCH", fmt.Sprintf("/api/comments/%d", ac), map[string]any{"text": "владелец правит чужое", "author": "owner"}, nil)
	do("owner edits own", owner, "PATCH", fmt.Sprintf("/api/comments/%d", oc), map[string]any{"text": "владелец правит своё", "author": "owner"}, nil)
	do("history visible", alice, "GET", fmt.Sprintf("/api/comments/%d/history", ac), nil, nil)
	do("history hidden", carol, "GET", fmt.Sprintf("/api/comments/%d/history", once("tracker comment", bob, "POST", tk(tr, "/comments"), map[string]any{"text": "tracker", "author": "bob"}, nil)), nil, nil)
	do("purge by editor", alice, "DELETE", fmt.Sprintf("/api/comments/%d/history", ac), nil, nil)
	do("purge by owner", owner, "DELETE", fmt.Sprintf("/api/comments/%d/history", ac), nil, nil)
	do("purge twice", owner, "DELETE", fmt.Sprintf("/api/comments/%d/history", ac), nil, nil)
	do("purge no history", owner, "DELETE", fmt.Sprintf("/api/comments/%d/history", once("fresh comment", alice, "POST", tk(d2, "/comments"), map[string]any{"text": "свежий", "author": "alice"}, nil)), nil, nil)
	do("purge unknown", owner, "DELETE", "/api/comments/99999/history", nil, nil)
	do("viewer deletes", bob, "DELETE", fmt.Sprintf("/api/comments/%d?author=bob", ac), nil, nil)
	do("alice deletes owners", alice, "DELETE", fmt.Sprintf("/api/comments/%d?author=alice", oc), nil, nil)
	do("owner deletes foreign", owner, "DELETE", fmt.Sprintf("/api/comments/%d?author=owner", ac), nil, nil)
	do("owner deletes again", owner, "DELETE", fmt.Sprintf("/api/comments/%d?author=owner", ac), nil, nil)
	do("alice deletes own", alice, "DELETE", fmt.Sprintf("/api/comments/%d?author=alice", once("alice second", alice, "POST", tk(d2, "/comments"), map[string]any{"text": "второй", "author": "alice"}, nil)), nil, nil)

	// Время: своё, чужое, владельца, чужой проект.
	aw := once("alice logs", alice, "POST", tk(d1, "/worklog"), map[string]any{"time": "1h", "author": "alice"}, nil)
	ow := once("owner logs", owner, "POST", tk(d1, "/worklog"), map[string]any{"time": "30m", "author": "owner"}, nil)
	do("viewer logs", bob, "POST", tk(d1, "/worklog"), map[string]any{"time": "1h", "author": "bob"}, nil)
	do("alice logs viewer project", alice, "POST", tk(tr, "/worklog"), map[string]any{"time": "1h", "author": "alice"}, nil)
	do("alice logs invisible", alice, "POST", tk(ops, "/worklog"), map[string]any{"time": "1h", "author": "alice"}, nil)
	do("viewer deletes worklog", bob, "DELETE", fmt.Sprintf("/api/worklog/%d?author=bob", aw), nil, nil)
	do("colleague deletes worklog", carol, "DELETE", fmt.Sprintf("/api/worklog/%d?author=carol", aw), nil, nil)
	do("alice deletes owners worklog", alice, "DELETE", fmt.Sprintf("/api/worklog/%d?author=alice", ow), nil, nil)
	do("owner deletes foreign worklog", owner, "DELETE", fmt.Sprintf("/api/worklog/%d?author=owner", aw), nil, nil)
	do("alice deletes own worklog", alice, "DELETE", fmt.Sprintf("/api/worklog/%d?author=alice", once("alice logs again", alice, "POST", tk(d2, "/worklog"), map[string]any{"time": "20m", "author": "alice"}, nil)), nil, nil)
	do("owner deletes own worklog", owner, "DELETE", fmt.Sprintf("/api/worklog/%d?author=owner", ow), nil, nil)

	// Вложения.
	aa := once("alice attaches", alice, "POST", tk(d1, "/attachments?author=alice"), []byte("alice"), file("a.txt"))
	oa := once("owner attaches", owner, "POST", tk(d1, "/attachments?author=owner"), []byte("owner"), file("o.txt"))
	do("viewer attaches", bob, "POST", tk(d1, "/attachments?author=bob"), []byte("bob"), file("b.txt"))
	do("alice attaches viewer project", alice, "POST", tk(tr, "/attachments?author=alice"), []byte("x"), file("x.txt"))
	do("alice attaches invisible", alice, "POST", tk(ops, "/attachments?author=alice"), []byte("x"), file("x.txt"))
	do("viewer deletes attachment", bob, "DELETE", fmt.Sprintf("/api/attachments/%d?author=bob", aa), nil, nil)
	do("colleague deletes attachment", carol, "DELETE", fmt.Sprintf("/api/attachments/%d?author=carol", aa), nil, nil)
	do("alice deletes owners attachment", alice, "DELETE", fmt.Sprintf("/api/attachments/%d?author=alice", oa), nil, nil)
	do("owner deletes foreign attachment", owner, "DELETE", fmt.Sprintf("/api/attachments/%d?author=owner", aa), nil, nil)
	do("owner deletes own attachment", owner, "DELETE", fmt.Sprintf("/api/attachments/%d?author=owner", oa), nil, nil)
	do("alice deletes unknown attachment", alice, "DELETE", "/api/attachments/99999?author=alice", nil, nil)

	// Связи: редактор своего проекта, наблюдатель, чужой проект, невидимая задача.
	do("editor links", alice, "POST", tk(d1, "/links"), map[string]any{"type": "blocks", "to": d2, "author": "alice"}, nil)
	do("editor links again", alice, "POST", tk(d1, "/links"), map[string]any{"type": "blocks", "to": d2, "author": "alice"}, nil)
	do("editor links cycle", alice, "POST", tk(d2, "/links"), map[string]any{"type": "blocks", "to": d1, "author": "alice"}, nil)
	do("viewer links", bob, "POST", tk(d1, "/links"), map[string]any{"type": "blocks", "to": d3, "author": "bob"}, nil)
	do("editor links viewer project", alice, "POST", tk(d1, "/links"), map[string]any{"type": "blocks", "to": tr, "author": "alice"}, nil)
	do("editor links from viewer project", alice, "POST", tk(tr, "/links"), map[string]any{"type": "blocks", "to": d1, "author": "alice"}, nil)
	do("editor links invisible", alice, "POST", tk(d1, "/links"), map[string]any{"type": "blocks", "to": ops, "author": "alice"}, nil)
	do("viewer unlinks", bob, "DELETE", tk(d1, fmt.Sprintf("/links?type=blocks&to=%d&author=bob", d2)), nil, nil)
	do("editor unlinks invisible", alice, "DELETE", tk(d1, fmt.Sprintf("/links?type=blocks&to=%d&author=alice", ops)), nil, nil)
	do("editor unlinks", alice, "DELETE", tk(d1, fmt.Sprintf("/links?type=blocks&to=%d&author=alice", d2)), nil, nil)
	do("owner links across", owner, "POST", tk(tr, "/links"), map[string]any{"type": "relates_to", "to": ops, "author": "owner"}, nil)
	do("owner unlinks across", owner, "DELETE", tk(tr, fmt.Sprintf("/links?type=relates_to&to=%d&author=owner", ops)), nil, nil)

	dumpSocial(t, st, &out)
	compareSocialGolden(t, "social_rights", stableStamps(out.String()))
}

func callAuth(t *testing.T, srv *httptest.Server, method, path string, body any, wantCode int) []byte {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+usersToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantCode {
		t.Fatalf("%s %s: %d, ждали %d: %s", method, path, resp.StatusCode, wantCode, out)
	}
	return out
}

// mcpAuth — вызов MCP с токеном агента.
func mcpAuth(t *testing.T, srv *httptest.Server, method string, params any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	req.Header.Set("Authorization", "Bearer "+usersToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("%s: %d %s", method, resp.StatusCode, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v: %s", method, err, raw)
	}
	if out["error"] != nil {
		t.Fatalf("%s: %v", method, out["error"])
	}
	return out["result"].(map[string]any)
}
