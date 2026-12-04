package main

// Тесты к третьему ревью (Э1): находки Fable по планированию и учёту времени.

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Выпуск с move_to "0" / 0 — отказ, а не разыменование nil; процесс жив.
func TestReleaseMoveToZero(t *testing.T) {
	srv := newTestServer(t)
	var v Version
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "author": "владелец"}, 201), &v)
	call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.1", "author": "владелец"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "fix_version": "1.0", "author": "владелец"}, 201)
	for _, mv := range []any{0, "0"} {
		body := call(t, srv, "POST", "/api/versions/"+itoa(v.ID)+"/release", map[string]any{"move_to": mv, "author": "владелец"}, 400)
		if !strings.Contains(string(body), "not a version") {
			t.Fatalf("move_to %v: %s", mv, body)
		}
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "release_version", "arguments": map[string]any{
		"project": "infra", "version": "1.0", "move_unfinished_to": "0", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "not a version") {
		t.Fatalf("MCP move_unfinished_to=0: %s", txt)
	}
	// Сервер жив и версия не выпущена.
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_versions", "arguments": map[string]any{"project": "infra"}}))
	if isErr || !strings.Contains(txt, `"unreleased"`) {
		t.Fatalf("после отказа: %s", txt)
	}
}

// Паника в обработчике MCP превращается в ошибку, процесс не падает.
func TestMCPRecoversPanics(t *testing.T) {
	h := recoverMCP(func(context.Context, string, mcp.Request) (mcp.Result, error) { panic("бум") })
	res, err := h(context.Background(), "tools/call", nil)
	if res != nil || err == nil || !strings.Contains(err.Error(), "internal server error") {
		t.Fatalf("recover: %v %v", res, err)
	}
}

// Префикс из истории ключей не достаётся другому проекту: иначе прежний
// ключ находил бы чужую задачу.
func TestPrefixHistoryNotReused(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "alpha", Prefix: ptr("ALP"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	old := mk(t, s, "старая", func(n *NewTask) { n.Project = "alpha" })
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("ALF"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	// Явно — отказ; выведенный — следующий свободный.
	_, err := s.CreateProject(ctx, ProjectInput{Key: "beta", Prefix: ptr("alp"), Author: "test"})
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "was used before") {
		t.Fatalf("префикс из истории: %v", err)
	}
	p, err := s.CreateProject(ctx, ProjectInput{Key: "alpine", Author: "test"})
	if err != nil || p.Prefix == "ALP" || p.Prefix == "ALF" {
		t.Fatalf("выведенный префикс: %v %+v", err, p)
	}
	if _, err := s.UpdateProject(ctx, "alpine", ProjectInput{Prefix: ptr("ALP"), Author: "test"}); err == nil {
		t.Fatal("смена на префикс из истории")
	}
	mk(t, s, "новая в alpine", func(n *NewTask) { n.Project = "alpine" })
	if id, err := s.Resolve(ctx, "ALP-1"); err != nil || id != old {
		t.Fatalf("прежний ключ ALP-1 → #%d (%v), ждали #%d", id, err, old)
	}
	// Ведущие нули: TSK-012 — это TSK-12, и по истории тоже.
	if id, err := s.Resolve(ctx, "alp-001"); err != nil || id != old {
		t.Fatalf("ALP-001 → #%d (%v)", id, err)
	}
	if id, err := s.Resolve(ctx, "ALF-0001"); err != nil || id != old {
		t.Fatalf("ALF-0001 → #%d (%v)", id, err)
	}
	if _, err := s.Resolve(ctx, "ALF-0"); err == nil {
		t.Fatal("ключ с номером 0")
	}
	// Свой текущий префикс проект сохраняет; пустой — отказ; в архиве — без смены.
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("alf"), Name: ptr("Альфа"), Author: "test"}); err != nil {
		t.Fatalf("тот же префикс: %v", err)
	}
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("  "), Author: "test"}); err == nil || !strings.Contains(err.Error(), "empty key prefix") {
		t.Fatalf("пустой префикс: %v", err)
	}
	if _, err := s.ArchiveProject(ctx, "alpha", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("ALX"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("префикс архивного проекта: %v", err)
	}
}

// Остаток в минутах: три списания по 20 минут против часа — ровно ноль, и
// удаление возвращает ровно списанное.
func TestRemainingInMinutes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := mk(t, s, "час", func(n *NewTask) { n.Project = "infra"; n.Hours = ptrF(1) })
	for i := 0; i < 3; i++ {
		must(t, errOnly(s.LogWork(ctx, id, LogWorkInput{Time: "20m", Author: "claude-test"})))
	}
	tk, _ := s.Get(ctx, id)
	if *tk.RemainingMin != 0 || tk.SpentMin != 60 || *tk.RemainingHours != 0 || tk.TimeOver() || tk.TimePct() != 100 {
		t.Fatalf("3×20м против часа: остаток %d, потрачено %d", *tk.RemainingMin, tk.SpentMin)
	}
	ws, _ := s.Worklogs(ctx, id)
	must(t, s.DeleteWorklog(ctx, ws[1].ID, "claude-test", false))
	if tk, _ := s.Get(ctx, id); *tk.RemainingMin != 20 {
		t.Fatalf("после удаления: %d", *tk.RemainingMin)
	}
	// Тридцать списаний по 1/3 ч — без дрейфа округления.
	id2 := mk(t, s, "десять", func(n *NewTask) { n.Project = "infra"; n.Hours = ptrF(10) })
	for i := 0; i < 30; i++ {
		must(t, errOnly(s.LogWork(ctx, id2, LogWorkInput{Hours: 1.0 / 3, Author: "claude-test"})))
	}
	if tk, _ := s.Get(ctx, id2); *tk.RemainingMin != 0 || tk.SpentMin != 600 {
		t.Fatalf("30×20м: остаток %d, потрачено %d", *tk.RemainingMin, tk.SpentMin)
	}
	// Меньше минуты — отказ.
	for _, h := range []float64{0.001, 0.008} {
		if _, err := s.LogWork(ctx, id2, LogWorkInput{Hours: h, Author: "claude-test"}); err == nil {
			t.Errorf("часы %v приняты", h)
		}
	}
	if _, err := s.LogWork(ctx, id2, LogWorkInput{Time: "0.2m", Author: "claude-test"}); err == nil {
		t.Error("0.2 минуты принято")
	}
}

// Оценка и остаток ограничены сверху: бесконечность ломала бы JSON.
func TestHoursCapped(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	for name, p := range map[string]Patch{
		"оценка +Inf":    {Hours: ptrF(math.Inf(1))},
		"оценка NaN":     {Hours: ptrF(math.NaN())},
		"оценка 20000":   {Hours: ptrF(20000)},
		"остаток +Inf":   {Remaining: ptrF(math.Inf(1))},
		"остаток 1e9":    {Remaining: ptrF(1e9)},
		"остаток -2":     {Remaining: ptrF(-2)},
		"остаток NaN":    {Remaining: ptrF(math.NaN())},
		"оценка 10000.1": {Hours: ptrF(10000.1)},
	} {
		p.Author = "test"
		if _, err := s.Update(ctx, id, p); err == nil {
			t.Errorf("%s принято", name)
		}
	}
	if _, err := s.Create(ctx, NewTask{Title: "б", Project: "infra", Hours: ptrF(math.Inf(1)), Author: "test"}); err == nil {
		t.Error("создание с оценкой +Inf")
	}
	if _, err := s.LogWork(ctx, id, LogWorkInput{Time: "1h", Remaining: ptrF(math.Inf(1)), Author: "claude-test"}); err == nil {
		t.Error("списание с остатком +Inf")
	}
	if tk, err := s.Update(ctx, id, Patch{Hours: ptrF(10000), Remaining: ptrF(10000), Author: "test"}); err != nil || *tk.RemainingHours != 10000 {
		t.Fatalf("потолок 10000 ч: %v", err)
	}
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "author": "владелец"}, 201)
	call(t, srv, "PATCH", "/api/tasks/INF-1", map[string]any{"estimate_hours": "1e400", "author": "владелец"}, 400)
	call(t, srv, "PATCH", "/api/tasks/INF-1", map[string]any{"remaining_hours": "1e400", "author": "владелец"}, 400)
	call(t, srv, "GET", "/api/tasks/INF-1", nil, 200)
}

// Чужую запись журнала работ по токену не удалить; владелец в интерфейсе — может.
func TestWorklogDeleteByAuthor(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	id := mk(t, st, "a", func(n *NewTask) { n.Project = "infra" })
	w1, err := st.LogWork(ctx, id, LogWorkInput{Time: "1h", Author: "claude-a"})
	if err != nil {
		t.Fatal(err)
	}
	w2, _ := st.LogWork(ctx, id, LogWorkInput{Time: "1h", Author: "claude-a"})
	json := header("Content-Type", "application/json")
	resp, body := do(t, "DELETE", srv.URL+"/api/worklog/"+itoa(w1.ID)+"?author=claude-b", "", bearer(testToken), json)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `logged by \"claude-a\"`) {
		t.Fatalf("чужая запись по токену: %d %s", resp.StatusCode, body)
	}
	if resp, body := do(t, "DELETE", srv.URL+"/api/worklog/"+itoa(w1.ID)+"?author=claude-a", "", bearer(testToken), json); resp.StatusCode != 200 {
		t.Fatalf("своя запись по токену: %d %s", resp.StatusCode, body)
	}
	// Владелец в интерфейсе — cookie после входа.
	form := header("Content-Type", "application/x-www-form-urlencoded")
	resp, _ = do(t, "POST", srv.URL+"/login", "token="+testToken+"&next=%2F", form)
	var ck *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == authCookie {
			ck = c
		}
	}
	withCookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: authCookie, Value: ck.Value}) }
	resp, body = do(t, "DELETE", srv.URL+"/api/worklog/"+itoa(w2.ID)+"?author="+url.QueryEscape("владелец"), "", withCookie,
		header("Origin", srv.URL), header("Sec-Fetch-Site", "same-origin"))
	if resp.StatusCode != 200 {
		t.Fatalf("владелец удаляет чужую запись: %d %s", resp.StatusCode, body)
	}
	if ws, _ := st.Worklogs(ctx, id); len(ws) != 0 {
		t.Fatalf("осталось записей: %d", len(ws))
	}
}

// Параллельные создания в одном проекте — разные номера, ключи без дыр.
func TestParallelCreatesGetDistinctKeys(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const n = 24
	keys := make([]string, n)
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tk, err := s.Create(ctx, NewTask{Title: "п" + itoa(int64(i)), Project: "infra", Author: "test"})
			if err != nil {
				errs <- err
				return
			}
			keys[i] = tk.Key
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	sort.Strings(keys)
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] || !strings.HasPrefix(k, "INF-") {
			t.Fatalf("ключи: %v", keys)
		}
		seen[k] = true
	}
	for i := 1; i <= n; i++ {
		if !seen["INF-"+itoa(int64(i))] {
			t.Fatalf("нет INF-%d: %v", i, keys)
		}
	}
}

// Миграция №9: остаток в часах → минуты с округлением, прежним записям
// журнала дельта — их минуты; перед миграцией — снимок.
func TestMigrationV8RemainingToMinutes(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v8.db")
	db := migrateTo(t, path, 8)
	mustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('p', 'p', 1, 'x', 'PP', 3)`)
	mustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, hours, remaining) VALUES
		(1, 'a', 'todo', 'p', 'ia', 'x', 'x', 1, 4, 1.3333333), (2, 'b', 'todo', 'p', 'ib', 'x', 'x', 2, NULL, NULL)`)
	mustExec(t, db, `INSERT INTO worklogs(task_id, author, minutes, day, created_at) VALUES (1, 'claude-a', 160, '2026-12-01', 'x')`)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v8 → v9: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	tk, _ := s.Get(ctx, 1)
	if tk.ExplicitMin == nil || *tk.ExplicitMin != 80 || tk.SpentMin != 160 {
		t.Fatalf("остаток после миграции: %+v", tk)
	}
	if tk, _ := s.Get(ctx, 2); tk.ExplicitMin != nil || tk.RemainingMin != nil {
		t.Fatalf("без остатка: %+v", tk)
	}
	ws, _ := s.Worklogs(ctx, 1)
	must(t, s.DeleteWorklog(ctx, ws[0].ID, "x", true))
	if tk, _ := s.Get(ctx, 1); *tk.ExplicitMin != 240 {
		t.Fatalf("удаление прежней записи: %d", *tk.ExplicitMin)
	}
	snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v8-*.db"))
	if len(snaps) != 1 {
		t.Fatalf("снимок перед миграцией: %v", snaps)
	}
}

// Переоткрытая задача выходит из закрытого спринта и снова планируется;
// отчёт закрытого спринта читает замороженный состав и не меняется.
func TestReopenedTaskLeavesClosedSprint(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	c1 := mkSprint(t, s, "infra", "С1", 0)
	c2 := mkSprint(t, s, "infra", "С2", 0)
	in := func(n *NewTask) { n.Project = "infra"; n.Sprint = "С1" }
	a := mk(t, s, "a", in, func(n *NewTask) { n.Points = ptrInt(3) })
	b := mk(t, s, "b", in, func(n *NewTask) { n.Points = ptrInt(2) })
	tail := mk(t, s, "хвост", in, func(n *NewTask) { n.Points = ptrInt(8) })
	must(t, errOnly(s.StartSprint(ctx, c1.ID, SprintInput{Author: "test"})))
	setStatus(t, s, a, "done")
	setStatus(t, s, b, "done")
	must(t, errOnly(s.CompleteSprint(ctx, c1.ID, CompleteInput{MoveTo: "backlog", Author: "test"})))
	report := func() (int, int, int, []int64) {
		t.Helper()
		sp, err := s.Sprint(ctx, c1.ID)
		if err != nil {
			t.Fatal(err)
		}
		ts, _ := s.SprintTasks(ctx, c1.ID)
		ids := []int64{}
		for _, x := range ts {
			ids = append(ids, x.ID)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		return sp.Tasks, sp.Points, sp.DonePoints, ids
	}
	n0, p0, d0, ids0 := report()
	// Объём — на момент завершения, вместе с хвостом (BOARD-29): 3+2+8.
	if n0 != 2 || p0 != 13 || d0 != 5 || len(ids0) != 2 {
		t.Fatalf("отчёт при завершении: %d задач, %d/%d SP, %v", n0, d0, p0, ids0)
	}
	// Сделанную вручную не вынуть и SP не поменять.
	for name, p := range map[string]Patch{"в бэклог": {Sprint: ptr("")}, "в С2": {Sprint: ptr("С2")}, "SP": {Points: ptrInt(1)}} {
		p.Author = "test"
		if _, err := s.Update(ctx, a, p); err == nil {
			t.Errorf("сделанная, %s: принято", name)
		}
	}
	// Переоткрыли — вынута с событием, планируется, SP меняются.
	setStatus(t, s, a, "in_progress")
	tk, _ := s.Get(ctx, a)
	if tk.SprintID != nil || !logHas(t, s, a, "Спринт: вынута из закрытого спринта «С1» (переоткрыта)") {
		t.Fatalf("переоткрытая: %+v", tk)
	}
	if _, err := s.Update(ctx, a, Patch{Sprint: ptr("С2"), Points: ptrInt(5), Author: "test"}); err != nil {
		t.Fatalf("переоткрытую не спланировать: %v", err)
	}
	// Переоткрыть и сразу в спринт — одной правкой.
	if tk, err := s.Update(ctx, b, Patch{Status: ptr("todo"), Sprint: ptr(itoa(c2.ID)), Author: "test"}); err != nil || tk.SprintName != "С2" {
		t.Fatalf("переоткрыть сразу в С2: %v %+v", err, tk)
	}
	// Отчёт закрытого спринта не изменился; задачи видны в его составе.
	if n, p, d, ids := report(); n != n0 || p != p0 || d != d0 || len(ids) != 2 || ids[0] != a || ids[1] != b {
		t.Fatalf("отчёт поплыл: %d задач, %d/%d SP, %v", n, d, p, ids)
	}
	if sp, _ := s.Sprint(ctx, c2.ID); sp.Tasks != 2 || sp.Points != 7 {
		t.Fatalf("С2: %+v", sp)
	}
	if tk, _ := s.Get(ctx, tail); tk.SprintID != nil {
		t.Fatalf("хвост: %+v", tk)
	}
	// Burndown закрытого — тоже заморожен.
	before, _ := s.Burndown(ctx, c1.ID)
	setStatus(t, s, a, "done")
	after, _ := s.Burndown(ctx, c1.ID)
	if len(before) != len(after) || *before[0].Remaining != *after[0].Remaining {
		t.Fatal("burndown закрытого изменился")
	}
}

// Миграция №10: уже закрытые спринты замораживаются, незакрытые задачи в них вынимаются.
func TestMigrationV9FreezesClosedSprints(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v9.db")
	db := migrateTo(t, path, 9)
	mustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('p', 'p', 1, 'x', 'PP', 4)`)
	mustExec(t, db, `INSERT INTO sprints(id, project, name, state, created_at) VALUES (1, 'p', 'Старый', 'closed', 'x'), (2, 'p', 'Идёт', 'active', 'x')`)
	mustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, points, sprint) VALUES
		(1, 'сделана', 'done', 'p', 'ia', 'x', 'x', 1, 3, 1),
		(2, 'переоткрыта раньше', 'todo', 'p', 'ib', 'x', 'x', 2, 2, 1),
		(3, 'в идущем', 'todo', 'p', 'ic', 'x', 'x', 3, 1, 2)`)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v9 → v10: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	if tk, _ := s.Get(ctx, 2); tk.SprintID != nil {
		t.Fatalf("незакрытая осталась в закрытом: %+v", tk)
	}
	if tk, _ := s.Get(ctx, 1); tk.SprintName != "Старый" {
		t.Fatalf("сделанная: %+v", tk)
	}
	sp, _ := s.Sprint(ctx, 1)
	if sp.Tasks != 2 || sp.Points != 5 || sp.DonePoints != 3 {
		t.Fatalf("замороженный состав: %+v", sp)
	}
	if sp, _ := s.Sprint(ctx, 2); sp.Tasks != 1 {
		t.Fatalf("идущий: %+v", sp)
	}
}

// Переезд статусов при смене процесса тоже вынимает переоткрытую задачу из
// закрытого спринта — с тем же событием.
func TestWorkflowSwitchReopenDetachesFromClosedSprint(t *testing.T) {
	s, wf := flowStore(t)
	ctx := context.Background()
	sp := mkSprint(t, s, "infra", "С1", 0)
	a := mk(t, s, "a", func(n *NewTask) { n.Project = "infra"; n.Sprint = "С1"; n.Points = ptrInt(3) })
	must(t, errOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	setStatus(t, s, a, "done")
	must(t, errOnly(s.CompleteSprint(ctx, sp.ID, CompleteInput{Author: "test"})))
	plan, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: wf.ID, DryRun: true, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	mapping := map[string]string{}
	for _, m := range plan.Moves {
		mapping[m.From] = m.To
	}
	mapping["done"] = "doing" // сделанная переоткрывается переездом
	if _, err := s.SetProjectWorkflow(ctx, "infra", ProjectWorkflowInput{WorkflowID: wf.ID, Mapping: mapping, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.Get(ctx, a)
	if tk.Status != "doing" || tk.SprintID != nil || !logHas(t, s, a, "Спринт: вынута из закрытого спринта «С1» (переоткрыта): изменён процесс проекта") {
		t.Fatalf("после смены процесса: %+v", tk)
	}
	if b, _ := s.Sprint(ctx, sp.ID); b.Points != 3 || b.DonePoints != 3 {
		t.Fatalf("отчёт закрытого: %+v", b)
	}
	ts, _ := s.SprintTasks(ctx, sp.ID)
	if len(ts) != 1 || !ts[0].LeftSprint {
		t.Fatalf("метка «вынута» в списке закрытого: %+v", ts)
	}
}

// Запись владельца по токену не удалить даже «своим» именем; восстановление
// остатка ограничено потолком.
func TestWorklogOwnerEntryAndRestoreClamp(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := mk(t, s, "a", func(n *NewTask) { n.Project = "infra"; n.Hours = ptrF(5) })
	w, _ := s.LogWork(ctx, id, LogWorkInput{Time: "1h", Author: "владелец"})
	if err := s.DeleteWorklog(ctx, w.ID, "владелец", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("запись владельца по токену: %v", err)
	}
	must(t, errOnly(s.Update(ctx, id, Patch{Remaining: ptrF(maxHours), Author: "test"})))
	must(t, s.DeleteWorklog(ctx, w.ID, "владелец", true))
	if tk, _ := s.Get(ctx, id); *tk.ExplicitMin != maxHours*60 {
		t.Fatalf("восстановление за потолок: %d", *tk.ExplicitMin)
	}
}

// Проект может вернуть свой прежний префикс, если все прежние ключи с ним — его задачи.
func TestProjectReturnsToOwnPrefix(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "alpha", Prefix: ptr("ALP"), Author: "test"})))
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "beta", Prefix: ptr("BET"), Author: "test"})))
	a := mk(t, s, "a", func(n *NewTask) { n.Project = "alpha" })
	must(t, errOnly(s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("ALF"), Author: "test"})))
	if p, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("ALP"), Author: "test"}); err != nil || p.Prefix != "ALP" {
		t.Fatalf("возврат своего префикса: %v", err)
	}
	if id, _ := s.Resolve(ctx, "ALF-1"); id != a {
		t.Fatal("ALF-1 потерялся")
	}
	// Задача ушла в другой проект — её прежний ключ ALP-2 чужой, возврат после смены запрещён.
	b := mk(t, s, "b", func(n *NewTask) { n.Project = "alpha" })
	must(t, errOnly(s.Update(ctx, b, Patch{Project: ptr("beta"), Author: "test"})))
	must(t, errOnly(s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("ALQ"), Author: "test"})))
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("ALP"), Author: "test"}); err == nil {
		t.Fatal("возврат префикса, ключи которого ведут в другой проект")
	}
	if _, err := s.UpdateProject(ctx, "beta", ProjectInput{Prefix: ptr("ALP"), Author: "test"}); err == nil {
		t.Fatal("чужой проект взял прежний префикс")
	}
}

// Миграция №11: оценки за потолком и бесконечные сняты с событием; задачам,
// вынутым миграцией №10, дописано событие.
func TestMigration11HoursAndDetachEvents(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v9.db")
	db := migrateTo(t, path, 9)
	mustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('p', 'p', 1, 'x', 'PP', 5)`)
	mustExec(t, db, `INSERT INTO sprints(id, project, name, state, created_at) VALUES (1, 'p', 'Старый', 'closed', 'x')`)
	mustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, hours, sprint) VALUES
		(1, 'огромная', 'todo', 'p', 'ia', 'x', 'x', 1, 20000, NULL),
		(2, 'бесконечная', 'todo', 'p', 'ib', 'x', 'x', 2, 1e999, NULL),
		(3, 'нормальная', 'done', 'p', 'ic', 'x', 'x', 3, 8, 1),
		(4, 'переоткрыта раньше', 'todo', 'p', 'id', 'x', 'x', 4, NULL, 1)`)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v9 → v11: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	for _, id := range []int64{1, 2} {
		tk, _ := s.Get(ctx, id)
		if tk.Hours != nil || !logHas(t, s, id, "снята миграцией №11") {
			t.Fatalf("#%d: %+v", id, tk)
		}
	}
	if tk, _ := s.Get(ctx, 3); tk.Hours == nil || *tk.Hours != 8 || logHas(t, s, 3, "вынута") {
		t.Fatalf("#3: %+v", tk)
	}
	if !logHas(t, s, 4, "Спринт: вынута из закрытого спринта «Старый» (была переоткрыта до миграции №10)") {
		t.Fatal("#4: нет события о выемке")
	}
	if _, err := json.Marshal(mustList(t, s, Filter{IncludeArchived: true})); err != nil {
		t.Fatalf("JSON после миграции: %v", err)
	}
}
