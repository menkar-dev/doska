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
		if !strings.Contains(string(body), "не версия") {
			t.Fatalf("move_to %v: %s", mv, body)
		}
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "release_version", "arguments": map[string]any{
		"project": "infra", "version": "1.0", "move_unfinished_to": "0", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "не версия") {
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
	if res != nil || err == nil || !strings.Contains(err.Error(), "внутренняя ошибка") {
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
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "уже был в ходу") {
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
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("  "), Author: "test"}); err == nil || !strings.Contains(err.Error(), "пустой префикс") {
		t.Fatalf("пустой префикс: %v", err)
	}
	if _, err := s.ArchiveProject(ctx, "alpha", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProject(ctx, "alpha", ProjectInput{Prefix: ptr("ALX"), Author: "test"}); err == nil || !strings.Contains(err.Error(), "в архиве") {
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
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `списал \"claude-a\"`) {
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
	dir := t.TempDir()
	path := filepath.Join(dir, "v8.db")
	db := migrateTo(t, path, 8)
	mustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('p', 'p', 1, 'x', 'PP', 3)`)
	mustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, hours, remaining) VALUES
		(1, 'a', 'todo', 'p', 'ia', 'x', 'x', 1, 4, 1.3333333), (2, 'b', 'todo', 'p', 'ib', 'x', 'x', 2, NULL, NULL)`)
	mustExec(t, db, `INSERT INTO worklogs(task_id, author, minutes, day, created_at) VALUES (1, 'claude-a', 160, '2026-12-01', 'x')`)
	db.Close()
	s, err := OpenStore(path, 0, filepath.Join(dir, "backups"))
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
