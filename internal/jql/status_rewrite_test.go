package jql

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

func statusIDsOfKey(t *testing.T, s *store.Store, key string) string {
	t.Helper()
	rows, err := s.DB.Query(`SELECT id FROM workflow_statuses WHERE key = ? ORDER BY id`, key)
	store.Must(t, err)
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id int64
		store.Must(t, rows.Scan(&id))
		ids = append(ids, fmt.Sprint(id))
	}
	if len(ids) == 0 {
		t.Fatalf("нет статуса %s", key)
	}
	return "#" + strings.Join(ids, "/")
}

// Сохранение переводит ключи и подписи статусов в номера, показ возвращает текущие ключи; всё остальное в запросе
// остаётся как набрано.
func TestStoreAndShowJQLStatuses(t *testing.T) {
	s, _ := jqlStore(t)
	ctx := context.Background()
	repo := s.FilterRepo()
	done, todo := statusIDsOfKey(t, s, "done"), statusIDsOfKey(t, s, "todo")

	for _, c := range []struct{ typed, stored string }{
		{`status = done`, `status = ` + done},
		{`status != "Done"`, `status != ` + done},
		{`project = infra AND status in (done, todo) ORDER BY priority`, `project = infra AND status in (` + done + `, ` + todo + `) ORDER BY priority`},
		{`title ~ "status = done" AND status = todo`, `title ~ "status = done" AND status = ` + todo},
		{`status = blocked`, `status = blocked`}, // прежний литерал blocked: не статус
		{`type = bug`, `type = bug`},
	} {
		stored, err := repo.StoreJQL(ctx, c.typed)
		if err != nil || stored != c.stored {
			t.Errorf("StoreJQL(%q) = %q, %v; want %q", c.typed, stored, err, c.stored)
			continue
		}
		again, err := repo.StoreJQL(ctx, stored)
		if err != nil || again != stored {
			t.Errorf("повторное сохранение %q = %q, %v", stored, again, err)
		}
		want := c.typed
		if strings.Contains(c.typed, `"Done"`) {
			want = strings.ReplaceAll(c.typed, `"Done"`, `done`)
		}
		if shown := repo.ShowJQL(ctx, stored); shown != want {
			t.Errorf("ShowJQL(%q) = %q; want %q", stored, shown, want)
		}
	}
	if _, err := repo.StoreJQL(ctx, `status = nope`); err == nil {
		t.Error("неизвестный статус сохранён")
	}
	if _, err := repo.StoreJQL(ctx, `status = #999999`); err == nil {
		t.Error("несуществующий номер сохранён")
	}
}

// Переименование ключа: фильтр показывает новый ключ и продолжает находить те же задачи; ключ у номера из разных
// процессов в показе собирается в in.
func TestSavedFilterFollowsStatusRename(t *testing.T) {
	store.SkipPG(t, "ключ статуса переименовывается прямым запросом SQLite")
	s, ids := jqlStore(t)
	ctx := context.Background()
	f, err := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr("Готово"), JQL: store.Ptr("status = done"), Author: "claude-a"})
	store.Must(t, err)
	if !strings.Contains(f.JQL, "#") || strings.Contains(f.JQL, "done") {
		t.Fatalf("фильтр хранит не номер: %q", f.JQL)
	}
	saved, err := s.FilterByRef(ctx, "Готово")
	store.Must(t, err)
	run := func() *store.SearchResult {
		res, err := s.Search(ctx, store.SearchInput{Filter: saved})
		store.Must(t, err)
		return res
	}
	if res := run(); res.Count != 1 || res.Tasks[0].ID != ids["done"] || res.JQL != "status = done" {
		t.Fatalf("до переименования: %d %q", res.Count, res.JQL)
	}

	store.MustExec(t, s.DB, `PRAGMA foreign_keys = OFF`)
	store.MustExec(t, s.DB, `UPDATE workflow_statuses SET key = 'finished' WHERE key = 'done'`)
	store.MustExec(t, s.DB, `UPDATE workflow_transitions SET from_key = 'finished' WHERE from_key = 'done'`)
	store.MustExec(t, s.DB, `UPDATE workflow_transitions SET to_key = 'finished' WHERE to_key = 'done'`)
	if res := run(); res.Count != 1 || res.Tasks[0].ID != ids["done"] || res.JQL != "status = finished" {
		t.Fatalf("после переименования: %d %q", res.Count, res.JQL)
	}
	if shown := s.FilterRepo().ShowJQL(ctx, saved.JQL); shown != "status = finished" {
		t.Fatalf("показ: %q", shown)
	}
}

// Номера из процессов с разными ключами показываются списком; = и != становятся in и not in.
func TestShowJQLSeveralKeys(t *testing.T) {
	s, _ := jqlStore(t)
	ctx := context.Background()
	var a, b int64
	store.Must(t, s.DB.QueryRow(`SELECT MIN(id) FROM workflow_statuses WHERE key = 'todo'`).Scan(&a))
	store.Must(t, s.DB.QueryRow(`SELECT MIN(id) FROM workflow_statuses WHERE key = 'done'`).Scan(&b))
	repo := s.FilterRepo()
	for _, c := range []struct{ stored, want string }{
		{fmt.Sprintf(`status = #%d/%d`, a, b), `status in (todo, done)`},
		{fmt.Sprintf(`status != #%d/%d AND type = bug`, a, b), `status not in (todo, done) AND type = bug`},
		{fmt.Sprintf(`status in (#%d/%d, in_progress)`, a, b), `status in (todo, done, in_progress)`},
		{fmt.Sprintf(`status = #%d/%d`, a, a), `status = todo`},
		{`status = #999999`, `status = #999999`}, // удалённый статус остаётся номером
	} {
		if got := repo.ShowJQL(ctx, c.stored); got != c.want {
			t.Errorf("ShowJQL(%q) = %q; want %q", c.stored, got, c.want)
		}
	}
}

// Запрос глазами читающего: 1 — видимый статус, 2 — чужой с ключом видимого статуса 1, 8 и 9 — чужие, 5 — удалён.
func TestNarrowJQLStatuses(t *testing.T) {
	s, _ := jqlStore(t)
	sight := func(id int64) (int64, bool) {
		switch id {
		case 1, 2:
			return 1, true
		case 8, 9:
			return 0, true
		}
		return 0, false
	}
	for _, c := range []struct{ stored, want string }{
		{`status = #1`, `status = #1`},
		{`status = #2`, `status = #1`},
		{`status != #8/2/1 AND type = bug`, `status != #1 AND type = bug`},
		{`status in (#8, #9, #1, #8, #9) ORDER BY key`, `status in (#1) ORDER BY key`},
		{`status in (#1 , #8, todo, #9)`, `status in (#1, todo)`},
		{`status not in (#8 , #5)`, `status not in (#5)`},
		{`status = #5`, `status = #5`},
		{`text ~ "#8"`, `text ~ "#8"`},
		{`status = #8`, ``},
		{`status in (#8, #9)`, ``},
		{`status = #1 OR NOT status = #8`, ``},
		{`status = nope`, ``},
	} {
		got, _, err := NarrowStatuses(context.Background(), s.DB, s.Dialect, c.stored, time.Now(), sight)
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%q = %q, %v; want %q", c.stored, got, err, c.want)
		}
	}
}

// Фильтр идёт по ключам своих номеров: статус с тем же ключом в новом процессе попадает в выдачу, а счётчик
// на панели считает то же, что открытый фильтр.
func TestSavedFilterCoversNewWorkflowWithSameKey(t *testing.T) {
	s, ids := jqlStore(t)
	ctx := context.Background()
	f, err := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr("Готово"), JQL: store.Ptr("status = done"), Author: "claude-a"})
	store.Must(t, err)
	saved, err := s.FilterByRef(ctx, "Готово")
	store.Must(t, err)

	in := store.StrictFlow()
	in.Name = "Свой"
	in.Statuses = append(in.Statuses[:1:1], workflowStatus("done", "Сделано", "done"))
	in.Transitions = nil
	wf, err := s.CreateWorkflow(ctx, in)
	store.Must(t, err)
	store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: "own", WorkflowID: wf.ID, Author: "test"})))
	extra := store.Mk(t, s, "В своём процессе", func(n *store.NewTask) { n.Project = "own" }, store.WithStatus("done"))

	res, err := s.Search(ctx, store.SearchInput{Filter: saved})
	store.Must(t, err)
	if res.Count != 2 || res.Tasks[0].ID != ids["done"] && res.Tasks[1].ID != ids["done"] {
		t.Fatalf("выдача фильтра: %d", res.Count)
	}
	if n := s.FilterCounts(ctx, []*store.SavedFilter{saved}, false)[f.ID]; n != res.Count {
		t.Fatalf("счётчик %d, выдача %d (задача %d)", n, res.Count, extra)
	}
}

func workflowStatus(key, label, category string) workflow.WStatus {
	return workflow.WStatus{Key: key, Label: label, Category: category}
}
