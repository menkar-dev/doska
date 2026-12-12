package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDerivePrefix(t *testing.T) {
	taken := map[string]bool{}
	for key, want := range map[string]string{
		"taskboard": "TSK", "parent-app": "PA", "child-android": "CA", "infra": "INF",
		"release": "RLS", "research": "RSR", "protocol": "PRT", "tracker-backend": "TB",
	} {
		if got := derivePrefix(key, taken); got != want {
			t.Errorf("%s → %s, ждали %s", key, got, want)
		}
	}
	if got := derivePrefix("tb", taken); got != "TB2" {
		t.Errorf("занятый TB → %s, ждали TB2", got)
	}
	if got := derivePrefix("9", map[string]bool{}); !rePrefix.MatchString(got) {
		t.Errorf("ключ из цифр → %q, не префикс", got)
	}
}

// migrateTo собирает базу на схеме №n — как её оставил бы старый бинарь.
func migrateTo(t *testing.T, path string, n int) *sql.DB {
	skipPG(t, "файл SQLite")
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := applyMigration(ctx, conn, i, migrations[i]); err != nil {
			t.Fatal(err)
		}
	}
	conn.Close()
	return db
}

func TestMigrationV4TypesAndKeys(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v4.db")
	db := migrateTo(t, path, 4)
	mustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES
		('release', 'release', 1, 'x'), ('taskboard', 'taskboard', 1, 'x')`)
	ins := `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at) VALUES (?, ?, 'todo', ?, ?, 'x', 'x')`
	for _, r := range []struct {
		id      int
		title   string
		project string
	}{
		{2, "Выпуск в сторы", "release"},       // метка эпик, есть дети → epic
		{5, "Ребёнок эпика", "release"},        // → task
		{7, "Обычная с подзадачей", "release"}, // дети есть, не эпик → task
		{8, "Подзадача обычной", "release"},    // родитель не эпик → subtask
		{9, "Эпик без детей", "taskboard"},     // метка epic, детей нет → task
		{10, "Э1 с детьми", "taskboard"},       // заголовок «Э1…» и дети → epic
		{11, "Ребёнок Э1", "taskboard"},        // → task
		{12, "Внучка", "taskboard"},            // родитель #11 (task) → subtask
		{13, "Без проекта", ""},                // ключа нет
	} {
		mustExec(t, db, ins, r.id, r.title, r.project, "r"+itoa(int64(r.id))+"a")
	}
	mustExec(t, db, `INSERT INTO labels(key, name, created_at) VALUES ('эпик', 'эпик', 'x'), ('epic', 'epic', 'x')`)
	mustExec(t, db, `INSERT INTO task_tags(task_id, tag) VALUES (2, 'эпик'), (9, 'epic')`)
	mustExec(t, db, `INSERT INTO task_links(kind, src, dst, created_at) VALUES
		('parent', 2, 5, 'x'), ('parent', 7, 8, 'x'), ('parent', 10, 11, 'x'), ('parent', 11, 12, 'x')`)
	db.Close()

	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v4 → v5: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	want := map[int64][2]string{
		2: {"epic", "RLS-1"}, 5: {"task", "RLS-2"}, 7: {"task", "RLS-3"}, 8: {"subtask", "RLS-4"},
		9: {"task", "TSK-1"}, 10: {"epic", "TSK-2"}, 11: {"task", "TSK-3"}, 12: {"subtask", "TSK-4"}, 13: {"task", ""},
	}
	for id, w := range want {
		tk, err := s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if tk.Type != w[0] || tk.Key != w[1] {
			t.Errorf("#%d: тип %s ключ %q, ждали %s %q", id, tk.Type, tk.Key, w[0], w[1])
		}
	}
	// Следующая задача проекта продолжает нумерацию.
	n, err := s.Create(ctx, NewTask{Title: "новая", Project: "release", Author: "test"})
	if err != nil || n.Key != "RLS-5" {
		t.Fatalf("новая задача: %v %+v", err, n)
	}
	a, _ := s.Audit(ctx, 10)
	found := false
	for _, e := range a {
		found = found || (e.Subject == "schema:5" && strings.Contains(e.Text, "эпиков 2, подзадач 2, задач 5"))
	}
	if !found {
		t.Fatalf("в журнале настроек нет итога миграции: %+v", a)
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "backups"))
	if len(ents) != 1 || !strings.HasPrefix(ents[0].Name(), "premigration-schema-v4-") {
		t.Fatalf("снимок перед миграцией: %v", ents)
	}
}

func TestTypeRules(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	epic := mk(t, s, "Эпик", func(n *NewTask) { n.Type = "epic"; n.Project = "infra" })
	child := mk(t, s, "В эпике", func(n *NewTask) { n.Parent = epic; n.Project = "infra" })
	sub := mk(t, s, "Под задачей", func(n *NewTask) { n.Parent = child; n.Project = "infra" })
	if c, _ := s.Get(ctx, child); c.Type != "task" {
		t.Fatalf("ребёнок эпика по умолчанию — task, а %s", c.Type)
	}
	if c, _ := s.Get(ctx, sub); c.Type != "subtask" {
		t.Fatalf("ребёнок задачи по умолчанию — subtask, а %s", c.Type)
	}
	bad := []struct {
		name string
		do   func() error
	}{
		{"подзадача прямо в эпике", func() error {
			_, err := s.Create(ctx, NewTask{Title: "x", Type: "subtask", Parent: epic, Author: "test"})
			return err
		}},
		{"эпик с родителем", func() error {
			_, err := s.Create(ctx, NewTask{Title: "x", Type: "epic", Parent: child, Author: "test"})
			return err
		}},
		{"задача с детьми → подзадача", func() error {
			_, err := s.Update(ctx, child, Patch{Type: ptr("subtask"), Author: "test"})
			return err
		}},
		{"ребёнок → эпик", func() error {
			_, err := s.Update(ctx, child, Patch{Type: ptr("epic"), Author: "test"})
			return err
		}},
		{"подзадаче — ребёнка", func() error { return s.Link(ctx, sub, "parent_of", mk(t, s, "y"), "test") }},
		{"неизвестный тип", func() error {
			_, err := s.Update(ctx, child, Patch{Type: ptr("feature"), Author: "test"})
			return err
		}},
	}
	for _, b := range bad {
		if err := b.do(); err == nil {
			t.Errorf("%s: прошло", b.name)
		}
	}
	// Отказ не оставил следов: тип и связи прежние.
	if c, _ := s.Get(ctx, child); c.Type != "task" || c.Parent != epic {
		t.Fatalf("после отказов: %+v", c)
	}
	if _, err := s.Update(ctx, sub, Patch{Type: ptr("баг"), Author: "test"}); err != nil {
		t.Fatalf("русское имя типа: %v", err)
	}
	if !logHas(t, s, sub, "Type: Subtask → Bug") {
		t.Fatal("смена типа не в журнале")
	}
	if got := mustList(t, s, Filter{Type: []string{"bug", "epic"}}); len(got) != 2 {
		t.Fatalf("фильтр по типу: %d", len(got))
	}
}

func TestKeysSurviveMoveAndPrefixChange(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "release", Prefix: ptr("rel"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "dup", Prefix: ptr("REL"), Author: "test"}); err == nil {
		t.Fatal("занятый префикс принят")
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "bad", Prefix: ptr("1X"), Author: "test"}); err == nil {
		t.Fatal("префикс с цифры принят")
	}
	a := mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	b := mk(t, s, "b", func(n *NewTask) { n.Project = "infra" })
	if tb, _ := s.Get(ctx, b); tb.Key != "INF-2" {
		t.Fatalf("ключ второй задачи: %q", tb.Key)
	}
	moved, err := s.Update(ctx, a, Patch{Project: ptr("release"), Author: "test"})
	if err != nil || moved.Key != "REL-1" {
		t.Fatalf("перенос: %v %+v", err, moved)
	}
	if !logHas(t, s, a, "Key: INF-1 → REL-1") {
		t.Fatal("смена ключа не в журнале")
	}
	// Номер в проекте не переиспользуется.
	c := mk(t, s, "c", func(n *NewTask) { n.Project = "infra" })
	if tc, _ := s.Get(ctx, c); tc.Key != "INF-3" {
		t.Fatalf("после переноса новый номер: %q", tc.Key)
	}
	for _, ref := range []string{"INF-1", "inf-1", "REL-1", "#" + itoa(a), itoa(a)} {
		if id, err := s.Resolve(ctx, ref); err != nil || id != a {
			t.Errorf("%s → %d %v", ref, id, err)
		}
	}
	if _, err := s.UpdateProject(ctx, "infra", ProjectInput{Prefix: ptr("ops"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"OPS-2", "INF-2"} {
		if id, err := s.Resolve(ctx, ref); err != nil || id != b {
			t.Errorf("после смены префикса %s → %d %v", ref, id, err)
		}
	}
	if _, err := s.Resolve(ctx, "OPS-99"); err == nil {
		t.Fatal("несуществующий ключ нашёлся")
	}
	// Без проекта — без ключа; в проект — с ключом.
	free := mk(t, s, "без проекта")
	if tf, _ := s.Get(ctx, free); tf.Key != "" || tf.Handle() != "#"+itoa(free) {
		t.Fatalf("задача без проекта: %+v", tf)
	}
	// Задачи архивного проекта: тип не меняется.
	must(t, s.Link(ctx, b, "relates_to", c, "test"))
	if _, err := s.ArchiveProject(ctx, "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, b, Patch{Type: ptr("bug"), Author: "test"}); err == nil {
		t.Fatal("тип задачи архивного проекта изменился")
	}
}

func TestKeysOverRESTAndMCP(t *testing.T) {
	srv := newTestServer(t)
	var epic, task Task
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Эпик", "type": "epic", "project": "infra", "author": "владелец"}, 201), &epic)
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Баг", "type": "bug", "project": "infra", "parent": "INF-1", "author": "владелец"}, 201), &task)
	if epic.Key != "INF-1" || task.Key != "INF-2" || task.Type != "bug" || task.Parent != epic.ID {
		t.Fatalf("создание: %+v %+v", epic, task)
	}
	var d TaskDetail
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/inf-2", nil, 200), &d)
	if d.ID != task.ID || d.Relations.Parent == nil || d.Relations.Parent.Key != "INF-1" || d.Relations.Parent.Type != "epic" {
		t.Fatalf("GET по ключу: %+v", d)
	}
	call(t, srv, "GET", "/api/tasks/NOPE-1", nil, 404)
	var list struct{ Tasks []Task }
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?type=bug", nil, 200), &list)
	if len(list.Tasks) != 1 || list.Tasks[0].ID != task.ID {
		t.Fatalf("фильтр type: %+v", list)
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?q=INF-1", nil, 200), &list)
	if len(list.Tasks) != 1 || list.Tasks[0].ID != epic.ID {
		t.Fatalf("поиск по ключу: %+v", list)
	}
	call(t, srv, "GET", "/api/tasks?type=feature", nil, 400)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra", "author": "владелец"}, 201)
	call(t, srv, "POST", "/api/tasks/INF-3/links", map[string]any{"type": "relates_to", "to": "INF-2", "author": "владелец"}, 200)
	call(t, srv, "DELETE", "/api/tasks/INF-3/links?type=relates_to&to=INF-2&author=владелец", nil, 200)

	// MCP: ключ и номер — везде.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_task", "arguments": map[string]any{"id": "INF-2"}}))
	if isErr || !strings.Contains(txt, `"key": "INF-2"`) {
		t.Fatalf("get_task по ключу: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
		"id": "INF-3", "type": "story", "author": "claude-test", "verbose": true}}))
	if isErr || !strings.Contains(txt, `"type": "story"`) {
		t.Fatalf("update_task type: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "link_tasks", "arguments": map[string]any{
		"from": "INF-1", "type": "parent_of", "to": 3, "author": "claude-test"}}))
	if isErr {
		t.Fatalf("link_tasks ключ+номер: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_tasks", "arguments": map[string]any{"type": "story", "parent": "INF-1"}}))
	if isErr || !strings.Contains(txt, `"count": 1`) || !strings.Contains(txt, `"key": "INF-3"`) {
		t.Fatalf("list_tasks type+parent: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"title": "в эпик подзадачей", "type": "subtask", "parent": "INF-1", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "эпик") {
		t.Fatalf("подзадача в эпике должна отклоняться: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "add_comment", "arguments": map[string]any{
		"id": "INF-404", "text": "x", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "INF-404") {
		t.Fatalf("неизвестный ключ: %s", txt)
	}

	// Интерфейс: ключ, иконка типа и фильтр типа.
	page := string(call(t, srv, "GET", "/backlog?type=story", nil, 200))
	if !strings.Contains(page, ">INF-3<") || !strings.Contains(page, "ti-story") || strings.Contains(page, ">INF-2<") {
		t.Fatal("бэклог с фильтром типа: нет ключа/иконки или лишняя задача")
	}
	page = string(call(t, srv, "GET", "/browse/INF-1", nil, 200))
	if !strings.Contains(page, "ti-epic") || !strings.Contains(page, "Add issue to epic") {
		t.Fatal("страница эпика по ключу")
	}
}
