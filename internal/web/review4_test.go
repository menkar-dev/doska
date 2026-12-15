package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/menkar-dev/doska/internal/issue"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Правки по проверке Э2 (Fable, 659b095..f4eb0a3).

func TestJQLDepthAndClauseCaps(t *testing.T) {
	s, _ := jqlStore(t)
	ctx := context.Background()
	ok := strings.Repeat("NOT ", 50) + "type = bug"
	if _, err := s.Search(ctx, store.SearchInput{JQL: ok}); err != nil {
		t.Fatalf("50 NOT: %v", err)
	}
	for name, jql := range map[string]string{
		"51 NOT":    strings.Repeat("NOT ", 51) + "type = bug",
		"500 NOT":   strings.Repeat("NOT ", 400) + "type = bug",
		"51 скобка": strings.Repeat("(", 51) + "type = bug" + strings.Repeat(")", 51),
		"смесь":     strings.Repeat("NOT (", 30) + "type = bug" + strings.Repeat(")", 30),
	} {
		_, err := s.Search(ctx, store.SearchInput{JQL: jql})
		if !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "position") || !strings.Contains(err.Error(), "nesting") {
			t.Errorf("%s: %v", name, err)
		}
		// Сохранить такой — тоже нельзя.
		if _, err := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr(name), JQL: store.Ptr(jql), Author: "claude-a"}); !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("%s сохранён: %v", name, err)
		}
	}
	many := "type = bug" + strings.Repeat(" OR type = bug", 100)
	if _, err := s.Search(ctx, store.SearchInput{JQL: many}); !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "more than 100 conditions") {
		t.Errorf("101 условие: %v", err)
	}
	if _, err := s.Search(ctx, store.SearchInput{JQL: "type = bug" + strings.Repeat(" OR type = bug", 99)}); err != nil {
		t.Errorf("100 условий: %v", err)
	}
}

func TestJQLLikeEscapesAndArchivedReveal(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	pct := store.Mk(t, s, "скидка 50% на всё", func(n *store.NewTask) { n.Project = "infra" })
	store.Mk(t, s, "скидка 500 на всё", func(n *store.NewTask) { n.Project = "infra" })
	und := store.Mk(t, s, "поле a_b", func(n *store.NewTask) { n.Project = "infra" })
	store.Mk(t, s, "поле axb", func(n *store.NewTask) { n.Project = "infra" })
	bs := store.Mk(t, s, `путь c:\tmp`, func(n *store.NewTask) { n.Project = "infra" })
	store.Mk(t, s, "путь c:tmp", func(n *store.NewTask) { n.Project = "infra" })
	for jql, want := range map[string]int64{`text ~ "50%"`: pct, `text ~ "a_b"`: und, `text ~ "c:\\tmp"`: bs} {
		if got := searchIDs(t, s, jql); len(got) != 1 || got[0] != want {
			t.Errorf("%s: %v, ждали [%d]", jql, got, want)
		}
	}
	// Архив открывает только положительное упоминание проекта.
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "old", Author: "test"})))
	arch := store.Mk(t, s, "в архиве", func(n *store.NewTask) { n.Project = "old" })
	store.Must(t, store.ErrOnly(s.ArchiveProject(ctx, "old", true, "test")))
	for jql, see := range map[string]bool{
		"project = old": true, "project IN (old, infra)": true,
		"project != infra": false, "project NOT IN (infra)": false, "NOT project = infra": false,
		"NOT (project = old)": false, "NOT NOT project = old": true,
	} {
		got := searchIDs(t, s, jql)
		has := false
		for _, id := range got {
			has = has || id == arch
		}
		if has != see {
			t.Errorf("%s: задача архива видна=%v, ждали %v", jql, has, see)
		}
	}
}

func TestSearchTruncationAndJQLOnTasks(t *testing.T) {
	srv, s, _ := bulkServer(t) // 4 задачи, одна из них закрыта
	ctx := context.Background()
	res, err := s.Search(ctx, store.SearchInput{JQL: "ORDER BY key", Limit: 2})
	if err != nil || !res.Truncated || res.Count != 2 || res.Total != 4 {
		t.Fatalf("обрезка: %v %+v", err, res)
	}
	if res, _ := s.Search(ctx, store.SearchInput{JQL: "ORDER BY key", Limit: 4}); res.Truncated || res.Total != 4 {
		t.Fatalf("ровно лимит: %+v", res)
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "search_tasks", "arguments": map[string]any{"jql": "ORDER BY key", "limit": 3}}))
	if isErr || !strings.Contains(txt, `"truncated": true`) || !strings.Contains(txt, `"total": 4`) {
		t.Fatalf("MCP обрезка: %s", txt)
	}
	// Давно закрытая: /api/tasks прячет, с jql= — как /api/search, нет.
	s.Now = func() time.Time { return time.Date(2027, 3, 1, 0, 0, 0, 0, time.Local) }
	var plain, withJQL struct {
		Tasks []*service.TaskDTO `json:"items"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?project=infra", nil, 200), &plain)
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?jql="+url.QueryEscape("project = infra"), nil, 200), &withJQL)
	var srch searchPage
	json.Unmarshal(call(t, srv, "GET", "/api/search?jql="+url.QueryEscape("project = infra"), nil, 200), &srch)
	if len(plain.Tasks) != 2 || len(withJQL.Tasks) != 3 || srch.Count != 3 {
		t.Fatalf("давно закрытые: без jql %d, с jql %d, search %d", len(plain.Tasks), len(withJQL.Tasks), srch.Count)
	}
}

func TestFiltersOverHTTPByBearerAndCookie(t *testing.T) {
	srv, _ := newSecureServer(t)
	js := header("Content-Type", "application/json")
	tok := bearer(testToken)
	mkF := func(body string, opts ...reqOpt) service.FilterDTO {
		resp, out := do(t, "POST", srv.URL+"/api/filters", body, append(opts, js)...)
		if resp.StatusCode != 201 {
			t.Fatalf("создать %s: %d %s", body, resp.StatusCode, out)
		}
		var f service.FilterDTO
		json.Unmarshal([]byte(out), &f)
		return f
	}
	agent := mkF(`{"name":"агента","jql":"type = bug","author":"claude-a"}`, tok)
	ck := login(t, srv)
	org := header("Origin", srv.URL)
	own := mkF(`{"name":"владельца","jql":"type = bug","author":"владелец"}`, withCk(ck), org)
	path := func(f service.FilterDTO) string { return fmt.Sprintf("%s/api/filters/%d", srv.URL, f.ID) }
	for _, c := range []struct {
		name, method, url, body string
		opts                    []reqOpt
		want                    int
	}{
		{"чужой PATCH по токену", "PATCH", path(agent), `{"jql":"type = story","author":"claude-b"}`, []reqOpt{tok, js}, 403},
		{"чужой DELETE по токену", "DELETE", path(agent) + "?author=claude-b", "", []reqOpt{tok}, 403},
		{"владельца PATCH по токену", "PATCH", path(own), `{"jql":"type = story","author":"claude-a"}`, []reqOpt{tok, js}, 403},
		{"владельца DELETE по токену", "DELETE", path(own) + "?author=claude-a", "", []reqOpt{tok}, 403},
		{"свой PATCH по токену", "PATCH", path(agent), `{"jql":"type = story","author":"claude-a"}`, []reqOpt{tok, js}, 200},
		{"от владельца по токену", "PATCH", path(agent), `{"jql":"type = story","author":"владелец"}`, []reqOpt{tok, js}, 403},
		{"владелец правит агентский", "PATCH", path(agent), `{"jql":"type = epic","author":"владелец"}`, []reqOpt{withCk(ck), org, js}, 200},
		{"свой DELETE по токену", "DELETE", path(agent) + "?author=claude-a", "", []reqOpt{tok}, 200},
		{"владелец удаляет свой", "DELETE", path(own) + "?author=владелец", "", []reqOpt{withCk(ck), org}, 200},
	} {
		if resp, out := do(t, c.method, c.url, c.body, c.opts...); resp.StatusCode != c.want {
			t.Errorf("%s: %d, ждали %d: %s", c.name, resp.StatusCode, c.want, out)
		}
	}
}

func TestSaveFilterByNameNotID(t *testing.T) {
	srv, s, _ := bulkServer(t)
	ctx := context.Background()
	first, _ := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr("первый"), JQL: store.Ptr("type = bug"), Author: "claude-a"})
	// Имя «1» ищется как имя, а не как фильтр №1: такого имени нет, а
	// создать имя из одних цифр нельзя — отказ, «первый» не тронут.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "save_filter", "arguments": map[string]any{
		"name": fmt.Sprint(first.ID), "jql": "type = story", "author": "claude-a"}}))
	if !isErr || !strings.Contains(txt, "digits only") {
		t.Fatalf("save_filter с именем-числом: %s", txt)
	}
	if f, _ := s.FilterByRef(ctx, "первый"); f.JQL != "type = bug" {
		t.Fatalf("перезаписан чужой по номеру: %+v", f)
	}
}

func flowAt(t *testing.T, s *store.Store, project string, days int) []service.FlowDayDTO {
	t.Helper()
	f, err := service.New(s).Reports().Flow(context.Background(), project, days, "")
	if err != nil {
		t.Fatal(err)
	}
	return f.Days
}

func TestFlowEdges(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 2, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	for _, k := range []string{"a", "b", "gone"} {
		store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: k, Author: "test"})))
	}
	x := store.Mk(t, s, "x", func(n *store.NewTask) { n.Project = "a" })
	store.Mk(t, s, "y", func(n *store.NewTask) { n.Project = "gone" })
	// День 2: x переезжает из a в b — a пустеет, у неё ноль, а не вчерашнее.
	day = day.AddDate(0, 0, 1)
	if _, err := s.Update(ctx, x, store.Patch{Project: store.Ptr("b"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if d := flowAt(t, s, "a", 2); len(d) != 2 || d[0].Values["backlog"] != 1 || d[1].Values["backlog"] != 0 {
		t.Fatalf("опустевший проект: %+v", d)
	}
	if d := flowAt(t, s, "b", 2); d[0].Values["backlog"] != 0 || d[1].Values["backlog"] != 1 {
		t.Fatalf("проект, куда переехали: %+v", d)
	}
	// День 3: никто ничего не писал — день наследует день 2.
	day = day.AddDate(0, 0, 1)
	if d := flowAt(t, s, "b", 3); len(d) != 3 || d[2].Values["backlog"] != 1 {
		t.Fatalf("день без записей: %+v", d)
	}
	// Запись без задач (комментарий) среза не пересчитывает.
	var n0 int
	s.DB.QueryRow(`SELECT COUNT(*) FROM flow_daily`).Scan(&n0)
	if _, err := s.Comment(ctx, x, "test", "просто слово"); err != nil {
		t.Fatal(err)
	}
	var n1 int
	s.DB.QueryRow(`SELECT COUNT(*) FROM flow_daily`).Scan(&n1)
	if n0 != n1 {
		t.Fatalf("комментарий пересчитал срез: %d → %d", n0, n1)
	}
	// Смена категории статуса в процессе — срез пересчитан: todo теперь «в работе».
	wf, _ := issue.WorkflowOf(context.Background(), s.WorkflowRepo(), "b")
	in := store.WorkflowInput{Name: wf.Name, Statuses: append([]workflow.WStatus{}, wf.Statuses...), Transitions: wf.Transitions, Author: "test"}
	for i := range in.Statuses {
		if in.Statuses[i].Key == "todo" {
			in.Statuses[i].Category = "active"
		}
	}
	in.Statuses = append(in.Statuses, workflow.WStatus{Key: "inbox", Label: "Входящие", Color: "#868e96", Category: "backlog"})
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil {
		t.Fatal(err)
	}
	if d := flowAt(t, s, "b", 1); d[0].Values["active"] != 1 || d[0].Values["backlog"] != 0 {
		t.Fatalf("после смены категории: %+v", d)
	}
	// Удаление проекта уносит его срезы.
	if err := s.DeleteProject(ctx, "gone", 1, "test"); err != nil {
		t.Fatal(err)
	}
	var left int
	s.DB.QueryRow(`SELECT COUNT(*) FROM flow_daily WHERE project = 'gone'`).Scan(&left)
	if left != 0 {
		t.Fatalf("срезов удалённого проекта: %d", left)
	}
}

func TestWaitsOwnerFlagDrivesDashboard(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	wf, _ := issue.WorkflowOf(context.Background(), s.WorkflowRepo(), "infra")
	in := store.WorkflowInput{Name: wf.Name, Statuses: append([]workflow.WStatus{}, wf.Statuses...), Transitions: wf.Transitions, Author: "test"}
	for i := range in.Statuses {
		switch in.Statuses[i].Key {
		case "waiting_owner":
			in.Statuses[i].WaitsOwner = false
		case "waiting_device":
			in.Statuses[i].WaitsOwner = true
		case "todo":
			in.Statuses[i].WaitsOwner = true // не waiting — отказ
		}
	}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "only possible for a status of category waiting") {
		t.Fatalf("флаг у todo: %v", err)
	}
	for i := range in.Statuses {
		if in.Statuses[i].Key == "todo" {
			in.Statuses[i].WaitsOwner = false
		}
	}
	if _, err := s.SaveWorkflow(ctx, wf.ID, in); err != nil {
		t.Fatal(err)
	}
	a := store.Mk(t, s, "ждёт устройства", store.WithStatus("waiting_device"))
	store.Mk(t, s, "ждёт владельца по ключу", store.WithStatus("waiting_owner"))
	d, err := service.New(s).Reports().Dashboard(ctx, "")
	if err != nil || d.WaitingTotal != 1 || d.WaitingOnMe[0].Task.ID != a {
		t.Fatalf("ждут меня по флагу: %v %+v", err, d.WaitingOnMe)
	}
}

func TestBulkLimitsAndLabelRollback(t *testing.T) {
	srv, s, id := bulkServer(t)
	ctx := context.Background()
	var ids []int64
	for i := 0; i < store.BulkMax; i++ {
		n, err := store.InsertID(context.Background(), s.DB, `INSERT INTO tasks(title, status_id, project, rank, created_at, updated_at) VALUES (?, (SELECT ws.id FROM projects p JOIN workflow_statuses ws ON ws.workflow_id = p.workflow_id AND ws.key = 'todo' WHERE p.key = 'infra'), 'infra', ?, '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`,
			fmt.Sprintf("пакет %d", i), fmt.Sprintf("z%04da", i))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n)
	}
	out := call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": ids, "priority": "P3", "author": "владелец"}, 200)
	if !strings.Contains(string(out), fmt.Sprintf(`"count":%d`, store.BulkMax)) && !strings.Contains(string(out), fmt.Sprintf(`"count": %d`, store.BulkMax)) {
		t.Fatalf("ровно %d: %.200s", store.BulkMax, out)
	}
	over := append(append([]any{}, toAny(ids)...), "NOPE-1")
	out = call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": over, "priority": "P2", "author": "владелец"}, 400)
	if !strings.Contains(string(out), "at most 500") {
		t.Fatalf("501 (с несуществующим ключом — отказ по счёту, не по ключу): %s", out)
	}
	big := `{"ids":[` + strings.Repeat(`"TSK-1",`, 20000) + `"TSK-1"],"priority":"P1","author":"владелец"}`
	if resp, body := do(t, "POST", srv.URL+"/api/tasks/bulk", big, header("Content-Type", "application/json")); resp.StatusCode != 400 || !strings.Contains(body, "KB") {
		t.Fatalf("огромное тело: %d %.200s", resp.StatusCode, body)
	}
	// Метка заводится в той же транзакции и откатывается, если отказала хоть одна задача.
	store.Must(t, store.ErrOnly(s.ArchiveProject(ctx, "web", true, "test")))
	_, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"], id["web"]}, AddLabels: []string{"новенькая"}, CreateLabels: true, Author: "claude-a"})
	var be *store.BulkError
	if !errors.As(err, &be) {
		t.Fatalf("архивная в пакете: %v", err)
	}
	ls, _ := s.Labels(ctx)
	for _, l := range ls {
		if l.Key == "новенькая" {
			t.Fatal("метка осталась после отката пакета")
		}
	}
}

func toAny(ids []int64) []any {
	out := make([]any, len(ids))
	for i, v := range ids {
		out[i] = v
	}
	return out
}

func TestReleasedVersionRefusedEverywhere(t *testing.T) {
	srv, s, id := bulkServer(t)
	ctx := context.Background()
	v, _ := s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr("0.9"), Author: "test"})
	if _, err := s.ReleaseVersion(ctx, v.ID, store.ReleaseInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, store.NewTask{Title: "в выпущенную", Project: "infra", FixVersion: "0.9", Author: "test"}); !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "already released") {
		t.Fatalf("создание: %v", err)
	}
	if _, err := s.Update(ctx, id["bug"], store.Patch{FixVersion: store.Ptr("0.9"), Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("правка: %v", err)
	}
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{id["bug"]}, FixVersion: "0.9", Author: "test"}); err == nil {
		t.Fatal("пакет в выпущенную")
	}
	if txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
		"id": id["bug"], "fix_version": "0.9", "author": "claude-test"}})); !isErr || !strings.Contains(txt, "already released") {
		t.Fatalf("MCP: %s", txt)
	}
}
