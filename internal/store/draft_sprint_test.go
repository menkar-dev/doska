package store

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

func drafts(t *testing.T, s *Store) (rows, issues int) {
	t.Helper()
	Must(t, s.DB.QueryRow(`SELECT COUNT(*), (SELECT COUNT(*) FROM tasks WHERE sprint IN (SELECT id FROM sprint_rows WHERE state = 'draft'))
		FROM sprint_rows WHERE state = 'draft'`).Scan(&rows, &issues))
	return rows, issues
}

func TestDraftBecomesTheSprint(t *testing.T) {
	s, err := openMemSeeded(t, 0)
	Must(t, err)
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
	mk := func() int64 { return Mk(t, s, "x", func(n *NewTask) { n.Project = "infra" }) }
	get := func(id int64) *Task {
		tk, err := s.Get(ctx, id)
		Must(t, err)
		return tk
	}
	move := func(id int64, to string) {
		t.Helper()
		now = now.Add(time.Second)
		Must(t, ErrOnly(s.Update(ctx, id, Patch{Sprint: &to, Author: "a"})))
	}
	waits, leaves := mk(), mk()
	if n, _ := drafts(t, s); n != 0 {
		t.Fatalf("a draft before anything was sent to next: %d", n)
	}
	move(waits, "next")
	move(leaves, "next")
	born, err := s.Create(ctx, NewTask{Title: "born", Project: "infra", Sprint: "next", Author: "a"})
	Must(t, err)
	if born.SprintID != nil || born.SprintName != "" || !born.NextSprint {
		t.Fatalf("an issue of the draft reads %+v", born)
	}
	if n, held := drafts(t, s); n != 1 || held != 3 {
		t.Fatalf("drafts %d holding %d", n, held)
	}
	var draft int64
	Must(t, s.DB.QueryRow(`SELECT id FROM sprint_rows`).Scan(&draft))
	for _, f := range []string{Itoa(draft), "#" + Itoa(draft)} {
		if list, err := s.List(ctx, Filter{Sprint: f}); err != nil || len(list) != 0 {
			t.Errorf("sprint=%s: %d %v", f, len(list), err)
		}
	}
	for jql, want := range map[string]int{"sprint IS EMPTY": 3, "sprint IS NOT EMPTY": 0, "sprint = next": 3, "sprint = active": 0, "sprint = " + Itoa(draft): 0} {
		if list, err := s.List(ctx, Filter{JQL: jql}); err != nil || len(list) != want {
			t.Errorf("%s: %d, want %d %v", jql, len(list), want, err)
		}
	}
	if _, err := s.Update(ctx, waits, Patch{Sprint: Ptr(Itoa(draft)), Author: "a"}); err == nil {
		t.Error("the draft was taken by number")
	}

	move(leaves, "")
	now = now.Add(time.Second)
	sp, err := s.CreateSprint(ctx, SprintInput{Name: Ptr("Sprint 1"), Author: "a"})
	Must(t, err)
	if sp.ID != draft || sp.State != "planned" || sp.Tasks != 2 {
		t.Fatalf("the draft did not become the sprint: %+v", sp)
	}
	if n, _ := drafts(t, s); n != 0 {
		t.Fatal("the draft stayed")
	}
	if tk := get(waits); tk.SprintName != "Sprint 1" || tk.NextSprint || tk.Status != "ready" || !LogHas(t, s, waits, "next sprint → Sprint 1") {
		t.Fatalf("after planning: %+v", tk)
	}

	// undo of the move out of the draft goes to the sprint it became
	seen := map[string]string{Itoa(leaves): get(leaves).UpdatedAt}
	now = now.Add(time.Second)
	_, err = issue.UndoMove(ctx, s.kitRepo(), issue.UndoInput{IDs: []int64{leaves}, Author: "a", IfUpdatedAt: seen})
	Must(t, err)
	if tk := get(leaves); tk.SprintID == nil || *tk.SprintID != sp.ID || tk.Status != "ready" || tk.NextSprint {
		t.Fatalf("undo: %+v", tk)
	}
}

// An issue whose status the sprint does not move is not written at all.
func TestDraftPlanningLeavesRowsAlone(t *testing.T) {
	s, err := OpenMem(t, 0)
	Must(t, err)
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
	id := Mk(t, s, "x", func(n *NewTask) { n.Project = "infra" })
	SetStatus(t, s, id, "in_progress")
	Must(t, s.Write(ctx, func(tx Tx) error { return s.taskTx(tx, tx).SetNextSprint(ctx, id, true, false) }))
	row := func() (out string) {
		Must(t, s.DB.QueryRow(`SELECT CAST(xmin AS TEXT) || ' ' || CAST(sprint AS TEXT) FROM tasks WHERE id = ?`, id).Scan(&out))
		return out
	}
	before := row()
	sp, err := s.CreateSprint(ctx, SprintInput{Author: "a"})
	Must(t, err)
	if after := row(); after != before || !strings.HasSuffix(after, " "+Itoa(sp.ID)) {
		t.Fatalf("row %q → %q, sprint %d", before, after, sp.ID)
	}
	if !LogHas(t, s, id, "next sprint → "+sp.Name) {
		t.Fatal("the history does not name the sprint")
	}
}

func TestOneDraft(t *testing.T) {
	s, err := OpenMem(t, 0)
	Must(t, err)
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
	// two instances: the lock of one store does not serialize them
	other, err := OpenPG(PgURL(t, s), 0)
	Must(t, err)
	t.Cleanup(func() { other.Close() })
	var ids []int64
	for range 8 {
		ids = append(ids, Mk(t, s, "x", func(n *NewTask) { n.Project = "infra" }))
	}
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := []*Store{s, other}[i%2].Update(ctx, id, Patch{Sprint: Ptr("next"), Author: "a"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n, held := drafts(t, s); n != 1 || held != len(ids) {
		t.Fatalf("drafts %d holding %d", n, held)
	}
	if _, err := s.DB.Exec(`INSERT INTO sprint_rows(name, state, created_at) VALUES ('second', 'draft', now())`); err == nil {
		t.Fatal("a second draft went in")
	}
}

// The table behind the view holds the draft: only draft_repo.go may read it. A query elsewhere takes sprints.
func TestOnlyTheDraftFileNamesTheSprintTable(t *testing.T) {
	Must(t, fs.WalkDir(os.DirFS(".."), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || p == "store/draft_repo.go" {
			return err
		}
		src, err := os.ReadFile(filepath.Join("..", p))
		if strings.Contains(string(src), "sprint_rows") {
			t.Errorf("%s names sprint_rows: read the view sprints, or put the query in store/draft_repo.go", p)
		}
		return err
	}))
}
