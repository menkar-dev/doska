package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

func TestUndoMoveKeepsFinishedWork(t *testing.T) {
	s, err := openMemSeeded(t, 0)
	Must(t, err)
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
	sp := MkSprint(t, s, "infra", "Sprint 1", 20)
	get := func(id int64) *Task {
		tk, err := s.Get(ctx, id)
		Must(t, err)
		return tk
	}
	mk := func() int64 { return Mk(t, s, "x", func(n *NewTask) { n.Project = "infra" }) }
	refused := func(id int64, word string) {
		t.Helper()
		was := *get(id)
		_, err := issue.UndoMove(ctx, s.kitRepo(), issue.UndoInput{IDs: []int64{id}, Author: "a", IfUpdatedAt: map[string]string{Itoa(id): was.UpdatedAt}})
		if err == nil || !strings.Contains(err.Error(), word) {
			t.Errorf("ждали отказ %q: %v", word, err)
		}
		if got := get(id); got.Status != was.Status || got.SprintName != was.SprintName {
			t.Errorf("сдвинулась: %s %s", got.Status, got.SprintName)
		}
	}

	reopen := mk()
	Must(t, ErrOnly(s.Update(ctx, reopen, Patch{Sprint: Ptr("Sprint 1"), Status: Ptr("cancelled"), Author: "a"})))
	refused(reopen, "reopen")

	finished := mk()
	Must(t, ErrOnly(s.Update(ctx, finished, Patch{Status: Ptr("cancelled"), Author: "a"})))
	Must(t, ErrOnly(s.Update(ctx, finished, Patch{Sprint: Ptr("Sprint 1"), Author: "a"})))
	Must(t, ErrOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "a"})))
	Must(t, ErrOnly(s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "backlog", Author: "a"})))
	refused(finished, "completed sprint")
}

func TestUndoMoveOnStandard(t *testing.T) {
	s, err := openMemSeeded(t, 0)
	Must(t, err)
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
	sp := MkSprint(t, s, "infra", "Sprint 1", 20)

	get := func(id int64) *Task {
		tk, err := s.Get(ctx, id)
		Must(t, err)
		return tk
	}
	state := func(ids ...int64) (out []string) {
		for _, id := range ids {
			tk := get(id)
			out = append(out, fmt.Sprintf("%s|%s|%t", tk.Status, tk.SprintName, tk.NextSprint))
		}
		return
	}
	move := func(sprint, author string, ids ...int64) {
		t.Helper()
		now = now.Add(time.Second)
		for _, id := range ids {
			Must(t, ErrOnly(s.Update(ctx, id, Patch{Sprint: &sprint, Author: author})))
		}
	}
	undo := func(author string, ids ...int64) error {
		in := issue.UndoInput{IDs: ids, Author: author, IfUpdatedAt: map[string]string{}}
		for _, id := range ids {
			in.IfUpdatedAt[Itoa(id)] = get(id).UpdatedAt
		}
		_, err := issue.UndoMove(ctx, s.kitRepo(), in)
		return err
	}
	order := func() (ids []int64) {
		rows, err := s.DB.Query(`SELECT id FROM tasks ORDER BY rank`)
		Must(t, err)
		defer rows.Close()
		for rows.Next() {
			var id int64
			Must(t, rows.Scan(&id))
			ids = append(ids, id)
		}
		return
	}
	refused := func(err error, word string, id int64) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), word) || !strings.Contains(err.Error(), get(id).Handle()) {
			t.Errorf("ждали отказ %q с %s: %v", word, get(id).Handle(), err)
		}
	}
	mk := func(path ...string) int64 {
		id := Mk(t, s, "x", func(n *NewTask) { n.Project = "infra" })
		move("Sprint 1", "a", id)
		for _, st := range path {
			SetStatus(t, s, id, st)
		}
		return id
	}

	ready, prog, rev, qa := mk(), mk("in_progress"), mk("in_progress", "review"), mk("in_progress", "review", "qa")
	all := []int64{ready, prog, rev, qa}
	was, ranks := state(all...), order()

	move("", "a", all...)
	left := state(all...)
	// one was edited after the move, one is foreign, one is old: none of them moves
	now = now.Add(time.Second)
	title := "y"
	seen := get(qa).UpdatedAt
	Must(t, ErrOnly(s.Update(ctx, qa, Patch{Title: &title, Author: "a"})))
	_, err = issue.UndoMove(ctx, s.kitRepo(), issue.UndoInput{IDs: []int64{rev, qa}, Author: "a",
		IfUpdatedAt: map[string]string{Itoa(rev): get(rev).UpdatedAt, Itoa(qa): seen}})
	refused(err, "changed", qa)
	refused(undo("a", rev, qa), "not this move", qa)
	refused(undo("b", rev), "somebody else", rev)
	now = now.Add(11 * time.Minute)
	refused(undo("a", rev), "10 minutes", rev)
	now = now.Add(-11 * time.Minute)
	if got := state(all...); !slices.Equal(got, left) {
		t.Fatalf("отказ что-то сдвинул: %v", got)
	}

	Must(t, undo("a", ready, prog, rev))
	if got := state(ready, prog, rev); !slices.Equal(got, was[:3]) {
		t.Errorf("вернулось %v, было %v", got, was[:3])
	}
	if !slices.Equal(order(), ranks) {
		t.Errorf("порядок: %v, был %v", order(), ranks)
	}
	if !strings.Contains(LogText(t, s, rev), "undone") {
		t.Errorf("история: %s", LogText(t, s, rev))
	}
	refused(undo("a", rev), "not this move", rev)

	// from the backlog into a sprint and back
	id := Mk(t, s, "b", func(n *NewTask) { n.Project = "infra" })
	move(Itoa(sp.ID), "a", id)
	Must(t, undo("a", id))
	if got := state(id)[0]; got != "todo||false" {
		t.Errorf("в бэклог: %s", got)
	}

	// from the "next sprint": nothing is planned, the issue is only marked
	Must(t, ErrOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "a"})))
	move("next", "a", id)
	marked := state(id)[0]
	if !get(id).NextSprint {
		t.Fatalf("не помечена: %s", marked)
	}
	move("", "a", id)
	Must(t, undo("a", id))
	if got := state(id)[0]; got != marked {
		t.Errorf("next: %s, было %s", got, marked)
	}
}
