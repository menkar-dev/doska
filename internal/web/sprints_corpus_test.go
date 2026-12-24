package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Жизнь спринта и ранг бэклога по REST и MCP: правка, старт, завершение с переносом хвоста, удаление,
// move_in_backlog с пересчётом рангов. Ответы на en и ru и дамп таблиц — байт в байт.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run TestSprintsCorpus (на SQLite и с -tags pg).
func TestSprintsCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return day }
	ctx := context.Background()

	strict, err := st.CreateWorkflow(ctx, store.WorkflowInput{Name: "Strict", Author: "test",
		Statuses: []workflow.WStatus{
			{Key: "todo", Label: "Backlog", Color: "#868e96", Category: "backlog"},
			{Key: "ready", Label: "To Do", Color: "#495057", Category: "active", Queue: true},
			{Key: "in_progress", Label: "In Progress", Color: "#3b5bdb", Category: "active"},
			{Key: "review", Label: "Code Review", Color: "#0c8599", Category: "active"},
			{Key: "qa", Label: "Testing", Color: "#5f3dc4", Category: "active"},
			{Key: "waiting_owner", Label: "Waiting for Owner", Color: "#b54708", Category: "waiting", WaitsOwner: true},
			{Key: "waiting_device", Label: "Waiting for Device", Color: "#7048e8", Category: "waiting"},
			{Key: "done", Label: "Done", Color: "#2b8a3e", Category: "done"},
			{Key: "cancelled", Label: "Won't Do", Color: "#adb5bd", Category: "cancelled"},
		},
		Transitions: strictGraph()})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.ProjectInput{{Key: "infra", WorkflowID: strict.ID}, {Key: "free"}} {
		p.Author = "test"
		if _, err := st.CreateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })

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
	mcp := func(name, tool string, args map[string]any, lang string) {
		t.Helper()
		fmt.Fprintf(&out, "## mcp %s [%s]\n", name, lang)
		a := map[string]any{"author": "claude-dev"}
		for k, v := range args {
			a[k] = v
		}
		if lang == "ru" {
			a["lang"] = "ru"
		}
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": tool, "arguments": a}))
		fmt.Fprintf(&out, "-- mcp %s err=%v\n%s\n", tool, isErr, txt)
	}
	mcpBoth := func(name, tool string, args map[string]any) {
		t.Helper()
		mcp(name, tool, args, "en")
		mcp(name, tool, args, "ru")
	}
	author := map[string]any{"author": "claude-dev"}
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
		json.Unmarshal(call(t, srv, "POST", "/api/tasks", body, 201), &o)
		return o.ID
	}
	patch := func(id int64, body map[string]any) {
		t.Helper()
		call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", id), with(body), 200)
	}
	sprint := func(body map[string]any) int64 {
		t.Helper()
		var o obj
		json.Unmarshal(call(t, srv, "POST", "/api/sprints", with(body), 201), &o)
		return o.ID
	}
	sp := func(id int64, tail string) string { return fmt.Sprintf("/api/sprints/%d%s", id, tail) }

	// Заведение и правка запланированного: имя, цель, даты, ёмкость и все отказы правки.
	s1 := sprint(map[string]any{"name": "S1", "goal": "первая", "start_date": "2026-12-01", "end_date": "2026-12-08", "capacity": 10})
	s2 := sprint(map[string]any{"name": "S2", "start_date": "2026-12-09", "end_date": "2026-12-16"})
	s3 := sprint(map[string]any{"name": "S3"})
	late := sprint(map[string]any{"name": "Late", "end_date": "2026-11-20"})
	spare := sprint(map[string]any{"name": "Spare"})
	both("create default name", "POST", "/api/sprints", with(map[string]any{}))
	both("create dup name", "POST", "/api/sprints", with(map[string]any{"name": "S1"}))
	both("create reserved name", "POST", "/api/sprints", with(map[string]any{"name": "next"}))
	both("create digits name", "POST", "/api/sprints", with(map[string]any{"name": "#42"}))
	both("create long name", "POST", "/api/sprints", with(map[string]any{"name": strings.Repeat("я", 61)}))
	both("create bad date", "POST", "/api/sprints", with(map[string]any{"name": "BadDate", "start_date": "2026-13-45"}))
	both("create start after end", "POST", "/api/sprints", with(map[string]any{"name": "Rev", "start_date": "2026-12-10", "end_date": "2026-12-01"}))
	both("create capacity", "POST", "/api/sprints", with(map[string]any{"name": "Cap", "capacity": 1001}))

	rest("update name", "PATCH", sp(s3, ""), with(map[string]any{"name": "S3 renamed"}), "en")
	rest("update goal", "PATCH", sp(s3, ""), with(map[string]any{"goal": "  цель  "}), "en")
	rest("update dates", "PATCH", sp(s3, ""), with(map[string]any{"start_date": "2026-12-17", "end_date": "2026-12-24"}), "en")
	rest("update capacity", "PATCH", sp(s3, ""), with(map[string]any{"capacity": 13}), "en")
	rest("update capacity clear", "PATCH", sp(s3, ""), with(map[string]any{"capacity": 0}), "en")
	rest("update nothing changes", "PATCH", sp(s3, ""), with(map[string]any{"goal": "цель"}), "en")
	rest("update empty body", "PATCH", sp(s3, ""), author, "en")
	both("update empty name", "PATCH", sp(s3, ""), with(map[string]any{"name": "  "}))
	both("update dup name", "PATCH", sp(s3, ""), with(map[string]any{"name": "S1"}))
	both("update reserved name", "PATCH", sp(s3, ""), with(map[string]any{"name": "Backlog"}))
	both("update digits name", "PATCH", sp(s3, ""), with(map[string]any{"name": "7"}))
	both("update long name", "PATCH", sp(s3, ""), with(map[string]any{"name": strings.Repeat("x", 61)}))
	both("update bad date", "PATCH", sp(s3, ""), with(map[string]any{"end_date": "вчера"}))
	both("update start after end", "PATCH", sp(s3, ""), with(map[string]any{"start_date": "2026-12-30"}))
	both("update capacity range", "PATCH", sp(s3, ""), with(map[string]any{"capacity": -1}))
	both("update long goal", "PATCH", sp(s3, ""), with(map[string]any{"goal": strings.Repeat("ц", 2001)}))
	both("update unknown", "PATCH", "/api/sprints/9999", with(map[string]any{"name": "Zed"}))
	mcpBoth("mcp update", "update_sprint", map[string]any{"sprint": "S3 renamed", "name": "S3", "goal": "из MCP", "capacity": 8})
	mcpBoth("mcp update dup", "update_sprint", map[string]any{"sprint": "S3", "name": "S2"})
	mcpBoth("mcp update dates", "update_sprint", map[string]any{"sprint": "S3", "start_date": "2026-12-17", "end_date": "2026-12-23"})
	mcpBoth("mcp update unknown", "update_sprint", map[string]any{"sprint": "Nope", "name": "Zed"})
	mcpBoth("mcp create", "create_sprint", map[string]any{"name": "FromMCP", "goal": "g", "start_date": "2026-12-20", "end_date": "2026-12-27", "capacity": 5})

	// Задачи первого спринта: сделанная, начатая, в очереди.
	a := mk("infra", "Сделанная", map[string]any{"estimate": 3, "assignee": "claude-qa"})
	b := mk("infra", "Начатая", map[string]any{"estimate": 5, "assignee": "claude-qa"})
	c := mk("infra", "В очереди", map[string]any{"estimate": 2})
	d := mk("infra", "Без оценки", nil)
	f := mk("free", "Свободная", map[string]any{"estimate": 1})
	for _, id := range []int64{a, b, c, d, f} {
		patch(id, map[string]any{"sprint": fmt.Sprint(s1)})
	}
	call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/watch", b), map[string]any{"author": "claude-ba"}, 200)

	// Старт: отказы до удачи.
	both("start unknown", "POST", "/api/sprints/9999/start", author)
	both("start end before start", "POST", sp(late, "/start"), author)
	both("start bad date", "POST", sp(s1, "/start"), with(map[string]any{"end_date": "потом"}))
	both("start start after end", "POST", sp(s1, "/start"), with(map[string]any{"start_date": "2026-12-20"}))
	both("complete not running", "POST", sp(s1, "/complete"), with(map[string]any{"move_to": "backlog"}))
	rest("start ok", "POST", sp(s1, "/start"), with(map[string]any{"goal": "поехали"}), "en")
	both("start second active", "POST", sp(s2, "/start"), author)
	both("start already running", "POST", sp(s1, "/start"), author)
	both("update active start locked", "PATCH", sp(s1, ""), with(map[string]any{"start_date": "2026-12-02"}))
	both("update active end empty", "PATCH", sp(s1, ""), with(map[string]any{"end_date": ""}))
	rest("update active end", "PATCH", sp(s1, ""), with(map[string]any{"end_date": "2026-12-10", "capacity": 9}), "en")
	patch(a, map[string]any{"status": "in_progress"})
	patch(a, map[string]any{"status": "review"})
	patch(a, map[string]any{"status": "qa"})
	patch(a, map[string]any{"status": "done"})
	patch(b, map[string]any{"status": "ready"})
	patch(b, map[string]any{"status": "in_progress"})
	day = day.Add(24 * time.Hour)
	patch(c, map[string]any{"status": "ready"})

	// Завершение: без выбора, неверный выбор, перенос в следующий спринт.
	both("complete unfinished no choice", "POST", sp(s1, "/complete"), author)
	both("complete move to self", "POST", sp(s1, "/complete"), with(map[string]any{"move_to": fmt.Sprint(s1)}))
	both("complete move to unknown", "POST", sp(s1, "/complete"), with(map[string]any{"move_to": "Nope"}))
	both("complete move to active word", "POST", sp(s1, "/complete"), with(map[string]any{"move_to": "active"}))
	both("complete bad move_to type", "POST", sp(s1, "/complete"), with(map[string]any{"move_to": []int{1}}))
	rest("complete next", "POST", sp(s1, "/complete"), with(map[string]any{"move_to": "next"}), "en")
	both("complete closed", "POST", sp(s1, "/complete"), with(map[string]any{"move_to": "backlog"}))
	both("update closed", "PATCH", sp(s1, ""), with(map[string]any{"name": "S1x"}))
	both("start closed", "POST", sp(s1, "/start"), author)
	both("delete closed", "DELETE", sp(s1, "?author=claude-dev"), nil)
	both("closed sprint history", "GET", sp(s1, ""), nil)

	// Второй спринт: хвост в бэклог (начатая задача сохраняет статус), без хвоста, итоги.
	day = day.Add(24 * time.Hour)
	rest("start second", "POST", sp(s2, "/start"), author, "en")
	for _, status := range []string{"in_progress", "review", "qa", "done"} {
		patch(c, map[string]any{"status": status})
	}
	rest("complete backlog", "POST", sp(s2, "/complete"), with(map[string]any{"move_to": "backlog"}), "en")
	both("closed sprint history after backlog", "GET", sp(s2, ""), nil)

	// Третий: пустой, затем с хвостом в новый спринт — по умолчанию и с описанием.
	mcp("mcp start default dates", "start_sprint", map[string]any{"sprint": "S3", "goal": "mcp-цель"}, "en")
	mcpBoth("mcp start running again", "start_sprint", map[string]any{"sprint": "S3"})
	rest("complete empty", "POST", sp(s3, "/complete"), author, "en")
	for _, id := range []int64{b, d} {
		patch(id, map[string]any{"sprint": fmt.Sprint(late)})
	}
	rest("late start with end today", "PATCH", sp(late, ""), with(map[string]any{"end_date": "2026-12-05"}), "en")
	rest("start late", "POST", sp(late, "/start"), author, "en")
	rest("complete next planned", "POST", sp(late, "/complete"), with(map[string]any{"move_to": "next"}), "en")

	// Новый спринт с именем из запроса и повторное «(continued)».
	fresh := sprint(map[string]any{"name": "Fresh"})
	for _, id := range []int64{b, d} {
		patch(id, map[string]any{"sprint": fmt.Sprint(fresh)})
	}
	rest("start fresh", "POST", sp(fresh, "/start"), author, "en")
	rest("complete new named", "POST", sp(fresh, "/complete"), with(map[string]any{"move_to": "new",
		"new_sprint": map[string]any{"name": "Следующий", "goal": "хвост", "start_date": "2026-12-20", "end_date": "2026-12-27", "capacity": 4}}), "en")
	var tail obj
	st.DB.QueryRow(`SELECT id FROM sprints WHERE name = ?`, "Следующий").Scan(&tail.ID)
	rest("start tail", "POST", sp(tail.ID, "/start"), author, "en")
	rest("complete new continued", "POST", sp(tail.ID, "/complete"), with(map[string]any{"move_to": "new"}), "en")
	rest("complete new continued again names", "GET", "/api/sprints?closed=1", nil, "en")
	mcpBoth("mcp complete unknown", "complete_sprint", map[string]any{"sprint": "Nope", "move_unfinished_to": "backlog"})

	// Удаление: плановый с задачами (без/с неверным/с верным подтверждением), пустой, идущий, закрытый.
	for _, id := range []int64{b, d, f} {
		patch(id, map[string]any{"sprint": fmt.Sprint(spare)})
	}
	both("delete without confirm", "DELETE", sp(spare, "?author=claude-dev"), nil)
	both("delete wrong confirm", "DELETE", sp(spare, "?confirm=1&author=claude-dev"), nil)
	rest("delete right confirm", "DELETE", sp(spare, "?confirm=3&author=claude-dev"), nil, "en")
	both("delete again", "DELETE", sp(spare, "?author=claude-dev"), nil)
	empty := sprint(map[string]any{"name": "Empty"})
	rest("delete empty", "DELETE", sp(empty, "?author=claude-dev"), nil, "en")
	running := sprint(map[string]any{"name": "Running"})
	patch(d, map[string]any{"sprint": fmt.Sprint(running)})
	call(t, srv, "POST", sp(running, "/start"), author, 200)
	both("delete active", "DELETE", sp(running, "?author=claude-dev"), nil)
	both("delete unknown", "DELETE", "/api/sprints/9999?author=claude-dev", nil)
	rest("complete running", "POST", sp(running, "/complete"), with(map[string]any{"move_to": "backlog"}), "en")
	var planned obj
	st.DB.QueryRow(`SELECT id FROM sprints WHERE name = ?`, "FromMCP").Scan(&planned.ID)
	rest("delete planned with tasks", "DELETE", sp(planned.ID, "?confirm=2&author=claude-dev"), nil, "en")
	var cont obj
	st.DB.QueryRow(`SELECT id FROM sprints WHERE name = ?`, "Следующий (continued)").Scan(&cont.ID)
	rest("delete continued", "DELETE", sp(cont.ID, "?author=claude-dev"), nil, "en")
	for _, name := range []string{"Sprint 6", "Sprint 7"} { // заведённые по умолчанию: «next» должен упереться в пустоту
		var id int64
		st.DB.QueryRow(`SELECT id FROM sprints WHERE name = ?`, name).Scan(&id)
		call(t, srv, "DELETE", sp(id, "?author=claude-dev"), nil, 200)
	}
	last := sprint(map[string]any{"name": "Last"})
	patch(d, map[string]any{"sprint": fmt.Sprint(last)})
	call(t, srv, "POST", sp(last, "/start"), author, 200)
	both("complete next none planned", "POST", sp(last, "/complete"), with(map[string]any{"move_to": "next"}))
	rest("complete last", "POST", sp(last, "/complete"), with(map[string]any{"move_to": "backlog"}), "en")
	mcpDel := sprint(map[string]any{"name": "MCPDel"})
	for _, id := range []int64{b, f} {
		patch(id, map[string]any{"sprint": fmt.Sprint(mcpDel)})
	}
	mcpBoth("mcp delete word", "delete_sprint", map[string]any{"sprint": "next"})
	mcpBoth("mcp delete no confirm", "delete_sprint", map[string]any{"sprint": "MCPDel"})
	mcp("mcp delete ok", "delete_sprint", map[string]any{"sprint": "MCPDel", "confirm": 2}, "en")
	mcpBoth("mcp delete closed", "delete_sprint", map[string]any{"sprint": "S1"})
	mcpBoth("mcp start closed", "start_sprint", map[string]any{"sprint": "S1"})
	mcpBoth("mcp complete not running", "complete_sprint", map[string]any{"sprint": "S2", "move_unfinished_to": "backlog"})

	// Ранг бэклога: до, после, края, отказы, пересчёт рангов.
	var r []int64
	for i := 0; i < 30; i++ {
		r = append(r, mk("infra", fmt.Sprintf("Ранг %02d", i), nil))
	}
	mv := func(id int64, key string, to int64) map[string]any {
		return with(map[string]any{key: to})
	}
	rest("move before", "POST", fmt.Sprintf("/api/tasks/%d/move", r[5]), mv(r[5], "before", r[2]), "en")
	rest("move after", "POST", fmt.Sprintf("/api/tasks/%d/move", r[6]), mv(r[6], "after", r[8]), "en")
	rest("move to head", "POST", fmt.Sprintf("/api/tasks/%d/move", r[9]), mv(r[9], "before", r[0]), "en")
	rest("move to tail", "POST", fmt.Sprintf("/api/tasks/%d/move", r[10]), mv(r[10], "after", r[29]), "en")
	both("move both", "POST", fmt.Sprintf("/api/tasks/%d/move", r[1]), with(map[string]any{"before": r[2], "after": r[3]}))
	both("move neither", "POST", fmt.Sprintf("/api/tasks/%d/move", r[1]), author)
	both("move self", "POST", fmt.Sprintf("/api/tasks/%d/move", r[1]), mv(r[1], "before", r[1]))
	both("move unknown", "POST", fmt.Sprintf("/api/tasks/%d/move", r[1]), mv(r[1], "before", 99999))
	both("move unknown task", "POST", "/api/tasks/99999/move", mv(0, "before", r[1]))
	patch(r[11], map[string]any{"sprint": fmt.Sprint(sprint(map[string]any{"name": "Keep"}))})
	both("move not backlog", "POST", fmt.Sprintf("/api/tasks/%d/move", r[11]), mv(r[11], "before", r[1]))
	both("move target not backlog", "POST", fmt.Sprintf("/api/tasks/%d/move", r[1]), mv(r[1], "after", r[11]))
	mcpBoth("mcp move before", "move_in_backlog", map[string]any{"id": r[12], "before": r[3]})
	mcpBoth("mcp move after by key", "move_in_backlog", map[string]any{"id": r[13], "after": r[4]})
	mcpBoth("mcp move both", "move_in_backlog", map[string]any{"id": r[12], "before": r[3], "after": r[4]})
	mcpBoth("mcp move self", "move_in_backlog", map[string]any{"id": r[12], "after": r[12]})
	for i := 14; i < 18; i++ { // каждый встаёт между прежним и целью
		rest(fmt.Sprintf("move squeeze %d", i), "POST", fmt.Sprintf("/api/tasks/%d/move", r[i]), mv(r[i], "before", r[1]), "en")
	}
	// Ключи на грани предела: следующий перенос даёт 17 знаков и пересчитывает ранги всей доски.
	st.DB.Exec(`UPDATE tasks SET rank = ? WHERE id = ?`, "m"+strings.Repeat("z", 15), r[20])
	st.DB.Exec(`UPDATE tasks SET rank = ? WHERE id = ?`, "n", r[22])
	rest("move overflow rebalance", "POST", fmt.Sprintf("/api/tasks/%d/move", r[21]), mv(r[21], "after", r[20]), "en")
	rest("move after rebalance", "POST", fmt.Sprintf("/api/tasks/%d/move", r[25]), mv(r[25], "before", r[20]), "en")

	tables := append([]struct{ name, order string }{}, scenarioTables...)
	tables = append(tables,
		struct{ name, order string }{"sprints", "id"},
		struct{ name, order string }{"sprint_tasks", "sprint_id, task_id"},
		struct{ name, order string }{"audit", "id"},
		struct{ name, order string }{"watchers", "task_id, who"},
		struct{ name, order string }{"task_keys", "key"})
	for _, tb := range tables {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	res := stableStamps(stableItemIDs(out.String()))
	gold := filepath.Join("testdata", "golden_sprints_"+scenarioBackend+".txt")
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
		t.Fatalf("спринты разошлись с эталоном (см. %s.got)", gold)
	}
}

// Права принципала на спринты и ранг: спринтами распоряжается только владелец, ранг — каждый в своих проектах.
// Только REST: у MCP принципала нет.
func TestSprintsRightsCorpus(t *testing.T) {
	srv, st := usersServer(t)
	// Даты спринта по умолчанию — от часов стора: без фиксации эталон устаревает назавтра.
	day := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return day }
	ctx := context.Background()
	for _, p := range []string{"doska", "tracker", "ops"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: p, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	mkTask := func(project, title string) int64 {
		task, err := st.Create(ctx, store.NewTask{Title: title, Project: project, Author: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	d1, d2, d3, tr, ops := mkTask("doska", "Доска раз"), mkTask("doska", "Доска два"), mkTask("doska", "Доска три"),
		mkTask("tracker", "Трекер"), mkTask("ops", "Операции")
	ua, _ := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
	ub, _ := st.CreateUser(ctx, store.UserInput{Username: "bob", Password: "bob-password-123"})
	st.SetMember(ctx, "doska", ua.ID, store.RoleEditor)
	st.SetMember(ctx, "tracker", ua.ID, store.RoleViewer)
	st.SetMember(ctx, "tracker", ub.ID, store.RoleEditor)
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	bob := mustLogin(t, srv, "bob", "bob-password-123")
	owner := mustLogin(t, srv, "owner", "owner-password-1")

	var out strings.Builder
	do := func(name string, s *sess, method, path string, body map[string]any) {
		t.Helper()
		for _, lang := range []string{"en", "ru"} {
			fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
			var rd io.Reader
			if body != nil {
				b, _ := json.Marshal(body)
				rd = bytes.NewReader(b)
			}
			req, _ := http.NewRequest(method, srv.URL+path, rd)
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(s.cookie)
			req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
			resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, resp.StatusCode, raw)
		}
	}
	do("owner creates", owner, "POST", "/api/sprints", map[string]any{"name": "Own", "author": "owner"})
	do("owner creates second", owner, "POST", "/api/sprints", map[string]any{"name": "Own2", "author": "owner"})
	do("owner plans", owner, "PATCH", fmt.Sprintf("/api/tasks/%d", d1), map[string]any{"sprint": "Own", "author": "owner"})
	do("editor creates", alice, "POST", "/api/sprints", map[string]any{"name": "Mine", "author": "alice"})
	do("editor updates", alice, "PATCH", "/api/sprints/1", map[string]any{"name": "Mine", "author": "alice"})
	do("editor starts", alice, "POST", "/api/sprints/1/start", map[string]any{"author": "alice"})
	do("editor deletes", alice, "DELETE", "/api/sprints/2?author=alice", nil)
	do("viewer-only member completes", bob, "POST", "/api/sprints/1/complete", map[string]any{"move_to": "backlog", "author": "bob"})
	do("owner starts", owner, "POST", "/api/sprints/1/start", map[string]any{"author": "owner"})
	do("editor completes", alice, "POST", "/api/sprints/1/complete", map[string]any{"move_to": "backlog", "author": "alice"})
	do("editor plans foreign", alice, "POST", "/api/sprints/2/plan", map[string]any{"add": []int64{tr}, "author": "alice"})
	do("editor plans invisible", alice, "POST", "/api/sprints/2/plan", map[string]any{"add": []int64{ops}, "author": "alice"})
	do("owner completes", owner, "POST", "/api/sprints/1/complete", map[string]any{"move_to": "next", "author": "owner"})
	do("owner deletes", owner, "DELETE", "/api/sprints/2?confirm=1&author=owner", nil)

	do("editor moves own", alice, "POST", fmt.Sprintf("/api/tasks/%d/move", d2), map[string]any{"before": d1, "author": "alice"})
	do("editor moves after own", alice, "POST", fmt.Sprintf("/api/tasks/%d/move", d3), map[string]any{"after": d1, "author": "alice"})
	do("editor moves viewer project", alice, "POST", fmt.Sprintf("/api/tasks/%d/move", tr), map[string]any{"before": d1, "author": "alice"})
	do("editor moves against viewer project", alice, "POST", fmt.Sprintf("/api/tasks/%d/move", d1), map[string]any{"before": tr, "author": "alice"})
	do("editor moves invisible", alice, "POST", fmt.Sprintf("/api/tasks/%d/move", ops), map[string]any{"before": d1, "author": "alice"})
	do("editor moves against invisible", alice, "POST", fmt.Sprintf("/api/tasks/%d/move", d1), map[string]any{"before": ops, "author": "alice"})
	do("viewer-only member moves", bob, "POST", fmt.Sprintf("/api/tasks/%d/move", d1), map[string]any{"before": d2, "author": "bob"})
	do("owner moves any", owner, "POST", fmt.Sprintf("/api/tasks/%d/move", ops), map[string]any{"before": tr, "author": "owner"})

	for _, tb := range []struct{ name, order string }{{"tasks", "id"}, {"entries", "id"}, {"notifications", "id"},
		{"sprints", "id"}, {"sprint_tasks", "sprint_id, task_id"}, {"audit", "id"}} {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	res := stableStamps(out.String())
	gold := filepath.Join("testdata", "golden_sprints_rights_"+scenarioBackend+".txt")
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
		t.Fatalf("права на спринты разошлись с эталоном (см. %s.got)", gold)
	}
}
