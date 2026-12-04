package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// DOSKA-60, миграция №25: статус blocked уходит из всех процессов вместе с
// переходами; сидевшие в нём задачи — в To Do (в спринте) или в Backlog, с
// событием; маркер блокировки остаётся (связь blocked_by не тронута).
func TestMigration25DropsBlockedStatus(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v24.db")
	db := migrateTo(t, path, 24) // копия базы на схеме до миграции
	// «Доска» — второй процесс; в обоих есть To Do (ready) и Blocked.
	mustExec(t, db, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, pos, queue) VALUES (1, 'ready', 'To Do', '#3b5bdb', 'active', 7, 1)`)
	mustExec(t, db, `INSERT INTO workflows(id, name, is_default, created_at, updated_at) VALUES (2, 'Доска', 0, 'x', 'x')`)
	mustExec(t, db, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, pos, queue) VALUES
		(2, 'todo', 'Backlog', '#868e96', 'backlog', 0, 0), (2, 'ready', 'To Do', '#3b5bdb', 'active', 1, 1),
		(2, 'blocked', 'Blocked', '#c0362c', 'waiting', 2, 0), (2, 'done', 'Done', '#2b8a3e', 'done', 3, 0)`)
	mustExec(t, db, `INSERT INTO workflow_transitions(workflow_id, from_key, to_key) VALUES
		(1, 'todo', 'ready'), (1, 'ready', 'blocked'), (1, 'blocked', 'ready'), (1, 'blocked', 'done'),
		(2, 'todo', 'ready'), (2, 'ready', 'blocked'), (2, 'blocked', 'todo')`)
	mustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at, prefix, next_seq) VALUES ('a', 'A', 1, 'x', 'PA', 10), ('b', 'B', 2, 'x', 'PB', 10)`)
	mustExec(t, db, `INSERT INTO sprints(id, name, state, created_at) VALUES (1, 'Sprint 1', 'active', 'x')`)
	mustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, seq, sprint) VALUES
		(1, 'в спринте', 'blocked', 'a', 'ia', 'x', 'x', 1, 1),
		(2, 'без спринта', 'blocked', 'a', 'ib', 'x', 'x', 2, NULL),
		(3, 'другой процесс', 'blocked', 'b', 'ic', 'x', 'x', 1, NULL),
		(4, 'не тронута', 'ready', 'a', 'id', 'x', 'x', 3, 1)`)
	mustExec(t, db, `INSERT INTO task_links(kind, src, dst, created_at) VALUES ('blocks', 4, 1, 'x')`)
	db.Close()

	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v24 → v25: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v24-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок перед миграцией: %v", snaps)
	}
	for wid := int64(1); wid <= 2; wid++ {
		w, err := s.Workflow(ctx, wid)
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
	if !logHas(t, s, 1, "Статус «Заблокирована» → «To Do»") || !logHas(t, s, 2, "Статус «Заблокирована» → «Бэклог»") ||
		!logHas(t, s, 3, "Статус «Blocked» → «Backlog»") {
		t.Fatalf("события миграции:\n%s\n%s\n%s", logText(t, s, 1), logText(t, s, 2), logText(t, s, 3))
	}
	if logHas(t, s, 4, "Статус «") {
		t.Fatal("чужой задаче написали событие")
	}
	var ic string
	s.db.QueryRow(`PRAGMA integrity_check`).Scan(&ic)
	var audits int
	s.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE author = 'миграция' AND text LIKE '%DOSKA-60%'`).Scan(&audits)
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
	s2, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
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
	s := newTestStore(t)
	ctx := context.Background()
	w, _ := s.WorkflowOf(ctx, "infra")
	if w.Status("blocked") != nil {
		t.Fatal("в стандартном процессе остался blocked")
	}
	for _, tr := range w.Transitions {
		if tr.From == "blocked" || tr.To == "blocked" {
			t.Fatalf("остался переход %+v", tr)
		}
	}
	id := mk(t, s, "задача", func(n *NewTask) { n.Project = "infra" })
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
	s := newTestStore(t)
	ctx := context.Background()
	in := func(n *NewTask) { n.Project = "infra" }
	blk := mk(t, s, "Сделать миграцию", in)
	b := mk(t, s, "Ждущая", in, func(n *NewTask) { n.Assignee = "claude-dev" })
	must(t, s.Link(ctx, b, "blocked_by", blk, "test"))
	if _, err := s.Watch(ctx, b, "claude-qa", true); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.Get(ctx, b)
	if len(tk.BlockedByOpen) != 1 || tk.BlockedByOpen[0] != "INF-1" || tk.BlockerRefs[0].Title != "Сделать миграцию" {
		t.Fatalf("маркер: %v %+v", tk.BlockedByOpen, tk.BlockerRefs)
	}
	before := tk.Status
	setStatus(t, s, blk, "in_progress")
	setStatus(t, s, blk, "done")
	log := logText(t, s, b)
	if !strings.Contains(log, "Unblocked: INF-1 Сделать миграцию is Готово") {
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
	setStatus(t, s, blk, "todo")
	if got, _ := s.Get(ctx, b); len(got.BlockedByOpen) != 1 || got.Status != before {
		t.Fatalf("переоткрытый блокер: %v, статус %s", got.BlockedByOpen, got.Status)
	}
}

// JQL: is: blocked, blocked = true и прежний status = blocked читаются одинаково.
func TestJQLIsBlocked(t *testing.T) {
	s := newTestStore(t)
	in := func(n *NewTask) { n.Project = "infra" }
	blk := mk(t, s, "блокер", in)
	a := mk(t, s, "ждёт", in)
	free := mk(t, s, "свободна", in)
	must(t, s.Link(context.Background(), a, "blocked_by", blk, "test"))
	for _, q := range []string{"is: blocked", "is:blocked", "IS: Blocked", "blocked = true", "status = blocked", `status IN (blocked, done)`, "NOT blocked = false"} {
		if got := searchIDs(t, s, q); len(got) != 1 || got[0] != a {
			t.Errorf("%s: %v", q, got)
		}
	}
	for _, q := range []string{"NOT is: blocked", "blocked = false", "status != blocked"} {
		if got := searchIDs(t, s, q); !sameSet(got, []int64{blk, free}) {
			t.Errorf("%s: %v", q, got)
		}
	}
	if got := searchIDs(t, s, "is: blocked AND project = infra ORDER BY key"); len(got) != 1 {
		t.Errorf("с AND: %v", got)
	}
	if _, err := s.Search(context.Background(), SearchInput{JQL: "is: stuck"}); err == nil {
		t.Error("is: stuck принято")
	}
	// Закрыли блокер — признак ушёл.
	setStatus(t, s, blk, "done")
	if got := searchIDs(t, s, "is: blocked"); len(got) != 0 {
		t.Errorf("после закрытия блокера: %v", got)
	}
	// Filter.Blocked — только открытые блокеры.
	if l := mustList(t, s, Filter{Blocked: true}); len(l) != 0 {
		t.Errorf("filter blocked: %d", len(l))
	}
}
