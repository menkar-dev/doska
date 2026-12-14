package store

import (
	"context"
	"github.com/menkar-dev/doska/internal/issue"
	"path/filepath"
	"strings"
	"testing"
)

// миграция №25: статус blocked уходит из всех процессов вместе с
// переходами; сидевшие в нём задачи — в To Do (в спринте) или в Backlog, с
// событием; маркер блокировки остаётся (связь blocked_by не тронута).
func TestMigration25DropsBlockedStatus(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v24.db")
	db := MigrateTo(t, path, 24) // копия базы на схеме до миграции
	// «Доска» — второй процесс; в обоих есть To Do (ready) и Blocked.
	MustExec(t, db, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, pos, queue) VALUES (1, 'ready', 'To Do', '#3b5bdb', 'active', 7, 1)`)
	MustExec(t, db, `INSERT INTO workflows(id, name, is_default, created_at, updated_at) VALUES (2, 'Доска', 0, 'x', 'x')`)
	MustExec(t, db, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, pos, queue) VALUES
		(2, 'todo', 'Backlog', '#868e96', 'backlog', 0, 0), (2, 'ready', 'To Do', '#3b5bdb', 'active', 1, 1),
		(2, 'blocked', 'Blocked', '#c0362c', 'waiting', 2, 0), (2, 'done', 'Done', '#2b8a3e', 'done', 3, 0)`)
	MustExec(t, db, `INSERT INTO workflow_transitions(workflow_id, from_key, to_key) VALUES
		(1, 'todo', 'ready'), (1, 'ready', 'blocked'), (1, 'blocked', 'ready'), (1, 'blocked', 'done'),
		(2, 'todo', 'ready'), (2, 'ready', 'blocked'), (2, 'blocked', 'todo')`)
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('a', 'A', 1, 'x', 'PA', 10), ('b', 'B', 2, 'x', 'PB', 10)`)
	MustExec(t, db, `INSERT INTO sprints(id, name, state, created_at) VALUES (1, 'Sprint 1', 'active', 'x')`)
	MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, sprint) VALUES
		(1, 'в спринте', 'blocked', 'a', 'ia', 'x', 'x', 1, 1),
		(2, 'без спринта', 'blocked', 'a', 'ib', 'x', 'x', 2, NULL),
		(3, 'другой процесс', 'blocked', 'b', 'ic', 'x', 'x', 1, NULL),
		(4, 'не тронута', 'ready', 'a', 'id', 'x', 'x', 3, 1)`)
	MustExec(t, db, `INSERT INTO task_links(kind, src, dst, created_at) VALUES ('blocks', 4, 1, 'x')`)
	db.Close()

	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v24 → v25: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v24-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок перед миграцией: %v", snaps)
	}
	for wid := int64(1); wid <= 2; wid++ {
		w, err := issue.LoadWorkflow(context.Background(), s.WorkflowRepo(), wid)
		if err != nil {
			t.Fatal(err)
		}
		if w.Status("blocked") != nil {
			t.Fatalf("процесс #%d: статус blocked остался", wid)
		}
		for _, tr := range w.Transitions {
			if tr.From == "blocked" || tr.To == "blocked" {
				t.Fatalf("процесс #%d: остался переход %+v", wid, tr)
			}
		}
	}
	want := map[int64]string{1: "ready", 2: "todo", 3: "todo", 4: "ready"}
	for id, st := range want {
		tk, err := s.Get(ctx, id)
		if err != nil || tk.Status != st {
			t.Fatalf("задача #%d: статус %v, ждали %s (%v)", id, tk, st, err)
		}
	}
	if !LogHas(t, s, 1, "Статус «Blocked» → «To Do»") || !LogHas(t, s, 2, "Статус «Blocked» → «Backlog»") ||
		!LogHas(t, s, 3, "Статус «Blocked» → «Backlog»") {
		t.Fatalf("события миграции:\n%s\n%s\n%s", LogText(t, s, 1), LogText(t, s, 2), LogText(t, s, 3))
	}
	if LogHas(t, s, 4, "Статус «") {
		t.Fatal("чужой задаче написали событие")
	}
	var ic string
	s.DB.QueryRow(`PRAGMA integrity_check`).Scan(&ic)
	var audits int
	s.DB.QueryRow(`SELECT COUNT(*) FROM audit WHERE author = 'миграция' AND text LIKE '%DOSKA-60%'`).Scan(&audits)
	if ic != "ok" || audits != 2 {
		t.Fatalf("целостность %s, записей журнала настроек %d", ic, audits)
	}
	// Связь не тронута: у задачи #1 открытый блокер #4 — маркер остался.
	tk, _ := s.Get(ctx, 1)
	if len(tk.BlockedByOpen) != 1 || len(tk.BlockerRefs) != 1 || tk.BlockerRefs[0].ID != 4 {
		t.Fatalf("маркер после миграции: %+v", tk.BlockedByOpen)
	}
	// Второй запуск на той же базе ничего не меняет.
	s.Close()
	s2, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if tk, _ := s2.Get(ctx, 1); tk.Status != "ready" {
		t.Fatalf("повторное открытие: %s", tk.Status)
	}
}

// На новой базе статуса blocked нет, и перейти в него нельзя ни одним путём.
func TestBlockedStatusGoneFromWorkflowAndTransitions(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	w, _ := issue.WorkflowOf(context.Background(), s.WorkflowRepo(), "infra")
	if w.Status("blocked") != nil {
		t.Fatal("в стандартном процессе остался blocked")
	}
	for _, tr := range w.Transitions {
		if tr.From == "blocked" || tr.To == "blocked" {
			t.Fatalf("остался переход %+v", tr)
		}
	}
	id := Mk(t, s, "задача", func(n *NewTask) { n.Project = "infra" })
	st := "blocked"
	if _, err := s.Update(ctx, id, Patch{Status: &st, Author: "test"}); err == nil {
		t.Fatal("перевод в blocked прошёл")
	}
	if tk, _ := s.Get(ctx, id); tk.Status != "todo" || len(tk.BlockedByOpen) != 0 {
		t.Fatalf("статус %s, blocked_by_open %v", tk.Status, tk.BlockedByOpen)
	}
}

// Блокер закрыт — событие «Unblocked: KEY Title is Done», уведомление
// исполнителю и наблюдателям, статус не меняется; переоткрыт — маркер вернулся.
func TestUnblockedEventNotifiesAssigneeAndWatchers(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	in := func(n *NewTask) { n.Project = "infra" }
	blk := Mk(t, s, "Сделать миграцию", in)
	b := Mk(t, s, "Ждущая", in, func(n *NewTask) { n.Assignee = "claude-dev" })
	Must(t, s.Link(ctx, b, "blocked_by", blk, "test"))
	if _, err := s.Watch(ctx, b, "claude-qa", true); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.Get(ctx, b)
	if len(tk.BlockedByOpen) != 1 || tk.BlockedByOpen[0] != "INF-1" || tk.BlockerRefs[0].Title != "Сделать миграцию" {
		t.Fatalf("маркер: %v %+v", tk.BlockedByOpen, tk.BlockerRefs)
	}
	before := tk.Status
	SetStatus(t, s, blk, "in_progress")
	SetStatus(t, s, blk, "done")
	log := LogText(t, s, b)
	if !strings.Contains(log, "Unblocked: INF-1 Сделать миграцию is Done") {
		t.Fatalf("журнал:\n%s", log)
	}
	got, _ := s.Get(ctx, b)
	if got.Status != before || len(got.BlockedByOpen) != 0 {
		t.Fatalf("статус %s (был %s), blocked_by_open %v", got.Status, before, got.BlockedByOpen)
	}
	for _, who := range []string{"claude-dev", "claude-qa"} {
		ns, _, err := s.Notifications(ctx, NotifyFilter{Who: who})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, n := range ns {
			found = found || (n.TaskID == b && strings.HasPrefix(n.Text, "Unblocked: INF-1"))
		}
		if !found {
			t.Fatalf("%s: нет уведомления о снятой блокировке: %+v", who, ns)
		}
	}
	// Закрывший сам не получает уведомления о собственном действии.
	if ns, _, _ := s.Notifications(ctx, NotifyFilter{Who: "test"}); len(ns) != 0 {
		t.Fatalf("автору пришло %d уведомлений", len(ns))
	}
	SetStatus(t, s, blk, "todo")
	if got, _ := s.Get(ctx, b); len(got.BlockedByOpen) != 1 || got.Status != before {
		t.Fatalf("переоткрытый блокер: %v, статус %s", got.BlockedByOpen, got.Status)
	}
}
