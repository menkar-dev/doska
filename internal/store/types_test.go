package store

import (
	"context"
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

func TestMigrationV4TypesAndKeys(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v4.db")
	db := MigrateTo(t, path, 4)
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES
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
		MustExec(t, db, ins, r.id, r.title, r.project, "r"+Itoa(int64(r.id))+"a")
	}
	MustExec(t, db, `INSERT INTO labels(key, name, created_at) VALUES ('эпик', 'эпик', 'x'), ('epic', 'epic', 'x')`)
	MustExec(t, db, `INSERT INTO task_tags(task_id, tag) VALUES (2, 'эпик'), (9, 'epic')`)
	MustExec(t, db, `INSERT INTO task_links(kind, src, dst, created_at) VALUES
		('parent', 2, 5, 'x'), ('parent', 7, 8, 'x'), ('parent', 10, 11, 'x'), ('parent', 11, 12, 'x')`)
	db.Close()

	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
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
	s := NewTestStore(t)
	ctx := context.Background()
	epic := Mk(t, s, "Эпик", func(n *NewTask) { n.Type = "epic"; n.Project = "infra" })
	child := Mk(t, s, "В эпике", func(n *NewTask) { n.Parent = epic; n.Project = "infra" })
	sub := Mk(t, s, "Под задачей", func(n *NewTask) { n.Parent = child; n.Project = "infra" })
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
			_, err := s.Update(ctx, child, Patch{Type: Ptr("subtask"), Author: "test"})
			return err
		}},
		{"ребёнок → эпик", func() error {
			_, err := s.Update(ctx, child, Patch{Type: Ptr("epic"), Author: "test"})
			return err
		}},
		{"подзадаче — ребёнка", func() error { return s.Link(ctx, sub, "parent_of", Mk(t, s, "y"), "test") }},
		{"неизвестный тип", func() error {
			_, err := s.Update(ctx, child, Patch{Type: Ptr("feature"), Author: "test"})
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
	if _, err := s.Update(ctx, sub, Patch{Type: Ptr("баг"), Author: "test"}); err != nil {
		t.Fatalf("русское имя типа: %v", err)
	}
	if !LogHas(t, s, sub, "Type: Subtask → Bug") {
		t.Fatal("смена типа не в журнале")
	}
	if got := MustList(t, s, Filter{Type: []string{"bug", "epic"}}); len(got) != 2 {
		t.Fatalf("фильтр по типу: %d", len(got))
	}
}

func TestKeysSurviveMoveAndPrefixChange(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "release", Prefix: Ptr("rel"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "dup", Prefix: Ptr("REL"), Author: "test"}); err == nil {
		t.Fatal("занятый префикс принят")
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "bad", Prefix: Ptr("1X"), Author: "test"}); err == nil {
		t.Fatal("префикс с цифры принят")
	}
	a := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	b := Mk(t, s, "b", func(n *NewTask) { n.Project = "infra" })
	if tb, _ := s.Get(ctx, b); tb.Key != "INF-2" {
		t.Fatalf("ключ второй задачи: %q", tb.Key)
	}
	moved, err := s.Update(ctx, a, Patch{Project: Ptr("release"), Author: "test"})
	if err != nil || moved.Key != "REL-1" {
		t.Fatalf("перенос: %v %+v", err, moved)
	}
	if !LogHas(t, s, a, "Key: INF-1 → REL-1") {
		t.Fatal("смена ключа не в журнале")
	}
	// Номер в проекте не переиспользуется.
	c := Mk(t, s, "c", func(n *NewTask) { n.Project = "infra" })
	if tc, _ := s.Get(ctx, c); tc.Key != "INF-3" {
		t.Fatalf("после переноса новый номер: %q", tc.Key)
	}
	for _, ref := range []string{"INF-1", "inf-1", "REL-1", "#" + Itoa(a), Itoa(a)} {
		if id, err := s.Resolve(ctx, ref); err != nil || id != a {
			t.Errorf("%s → %d %v", ref, id, err)
		}
	}
	if _, err := s.UpdateProject(ctx, "infra", ProjectInput{Prefix: Ptr("ops"), Author: "test"}); err != nil {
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
	free := Mk(t, s, "без проекта")
	if tf, _ := s.Get(ctx, free); tf.Key != "" || tf.Handle() != "#"+Itoa(free) {
		t.Fatalf("задача без проекта: %+v", tf)
	}
	// Задачи архивного проекта: тип не меняется.
	Must(t, s.Link(ctx, b, "relates_to", c, "test"))
	if _, err := s.ArchiveProject(ctx, "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, b, Patch{Type: Ptr("bug"), Author: "test"}); err == nil {
		t.Fatal("тип задачи архивного проекта изменился")
	}
}
