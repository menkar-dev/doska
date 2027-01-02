package service

import (
	"context"
	"sort"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// The composition is frozen at completion (sprint_tasks, the moved tail included), so read only that.

const histHitsMax = 5

type ClosedHit struct {
	Task *store.Task
	Done bool
}

type ClosedSprintDTO struct {
	*SprintDTO
	Hits []ClosedHit
	More int // hits beyond histHitsMax
	Hit  bool
}

type HistRow struct {
	ID     int64
	Task   *store.Task // nil: the issue is deleted
	Points *int        // as of the closing
	Done   bool
	Open   bool // not done at the closing and moved on
	Cancel bool
}

type HistFilter struct {
	Q, Project, Assignee, Type string
}

func (f HistFilter) any() bool {
	return f.Q != "" || f.Project != "" || f.Assignee != "" || f.Type != ""
}

type SprintHistoryDTO struct {
	Sprint                           *SprintDTO
	Prev, Next                       *SprintDTO // Prev is the one closed earlier.
	Closed                           []*SprintDTO
	Done, Undone                     []*HistRow
	Total                            int // without the filter and without cancelled ones
	Shown                            int
	DoneN, DoneSP, UndoneN, UndoneSP int // by the rows left after the filter
	UndoneCancelled                  int // not counted
}

func (s *SprintService) ClosedList(ctx context.Context, q string) ([]*ClosedSprintDTO, error) {
	closed, err := s.repo.ClosedSprints(ctx)
	if err != nil {
		return nil, err
	}
	by, err := s.repo.ClosedMembers(ctx, 0)
	if err != nil {
		return nil, err
	}
	out := make([]*ClosedSprintDTO, 0, len(closed))
	for _, sp := range closed {
		issue.ApplyHist(sp, by[sp.ID])
		out = append(out, &ClosedSprintDTO{SprintDTO: sprintDTO(sp)})
	}
	q = strings.TrimSpace(q)
	if q == "" {
		return out, nil
	}
	lq := strings.ToLower(q)
	seen := map[int64]bool{}
	var ids []int64
	for _, ms := range by {
		for _, m := range ms {
			if !seen[m.TaskID] {
				seen[m.TaskID] = true
				ids = append(ids, m.TaskID)
			}
		}
	}
	found := map[int64]*store.Task{}
	if len(ids) > 0 {
		ts, err := s.tasks.List(ctx, store.Filter{IDs: ids, Q: q})
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			found[t.ID] = t
		}
	}
	kept := out[:0]
	for _, cs := range out {
		cs.Hit = strings.Contains(strings.ToLower(cs.Name), lq) || strings.Contains(strings.ToLower(cs.Goal), lq)
		for _, m := range by[cs.ID] {
			if t := found[m.TaskID]; t != nil {
				if len(cs.Hits) < histHitsMax {
					cs.Hits = append(cs.Hits, ClosedHit{t, m.Done()})
				} else {
					cs.More++
				}
			}
		}
		if cs.Hit || len(cs.Hits) > 0 {
			kept = append(kept, cs)
		}
	}
	return kept, nil
}

// A sprint that is not closed reads as not found.
func (s *SprintService) History(ctx context.Context, id int64, f HistFilter) (*SprintHistoryDTO, error) {
	closed, err := s.repo.ClosedSprints(ctx)
	if err != nil {
		return nil, err
	}
	var cur, prev, next *issue.Sprint
	for i, sp := range closed {
		if sp.ID == id {
			cur = sp
			if i > 0 {
				next = closed[i-1]
			}
			if i+1 < len(closed) {
				prev = closed[i+1]
			}
		}
	}
	if cur == nil {
		return nil, i18n.NotFound("err.nf.sprint_id", id)
	}
	by, err := s.repo.ClosedMembers(ctx, id)
	if err != nil {
		return nil, err
	}
	ms := by[id]
	issue.ApplyHist(cur, ms)
	ids := make([]int64, 0, len(ms))
	for _, m := range ms {
		ids = append(ids, m.TaskID)
	}
	tasks := map[int64]*store.Task{}
	if len(ids) > 0 {
		ts, err := s.tasks.List(ctx, store.Filter{IDs: ids})
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			tasks[t.ID] = t
		}
	}
	var match map[int64]bool
	if f.Q != "" && len(ids) > 0 {
		ts, err := s.tasks.List(ctx, store.Filter{IDs: ids, Q: f.Q})
		if err != nil {
			return nil, err
		}
		match = map[int64]bool{}
		for _, t := range ts {
			match[t.ID] = true
		}
	}
	h := &SprintHistoryDTO{Closed: sprintDTOs(closed), Sprint: sprintDTO(cur), Prev: sprintDTO(prev), Next: sprintDTO(next)}
	sort.SliceStable(ms, func(i, j int) bool { return taskRank(tasks[ms[i].TaskID]) < taskRank(tasks[ms[j].TaskID]) })
	for _, m := range ms {
		t := tasks[m.TaskID]
		if !m.Cancelled() {
			h.Total++
		}
		if f.any() && !f.admits(t, match) {
			continue
		}
		row := &HistRow{ID: m.TaskID, Task: t, Points: m.Points, Done: m.Done(), Open: m.Open(), Cancel: m.Cancelled()}
		if !m.Cancelled() {
			h.Shown++
		}
		if row.Done {
			h.Done = append(h.Done, row)
		} else {
			h.Undone = append(h.Undone, row)
		}
	}
	h.DoneN, h.DoneSP = histCounts(h.Done)
	h.UndoneN, h.UndoneSP = histCounts(h.Undone)
	for _, r := range h.Undone {
		if r.Cancel {
			h.UndoneCancelled++
		}
	}
	return h, nil
}

// deleted ones go last
func taskRank(t *store.Task) string {
	if t == nil {
		return "\xff"
	}
	return t.Rank
}

// A deleted issue (nil) matches no filter.
func (f HistFilter) admits(t *store.Task, match map[int64]bool) bool {
	if t == nil {
		return false
	}
	switch {
	case f.Q != "" && !match[t.ID]:
		return false
	case f.Project != "" && t.Project != f.Project:
		return false
	case f.Type != "" && t.Type != f.Type:
		return false
	case f.Assignee == "none" && t.Assignee != "":
		return false
	case f.Assignee != "" && f.Assignee != "none" && t.Assignee != f.Assignee:
		return false
	}
	return true
}

func histCounts(rows []*HistRow) (n, pts int) {
	for _, r := range rows {
		if r.Cancel {
			continue
		}
		n++
		if r.Points != nil {
			pts += *r.Points
		}
	}
	return
}

// the same composition as CarriedOver
func (s *SprintService) carriedTotals(ctx context.Context) (map[int64]CarriedOverDTO, error) {
	by, err := s.repo.ClosedMembers(ctx, 0)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]CarriedOverDTO, len(by))
	for id, ms := range by {
		var c CarriedOverDTO
		for _, m := range ms {
			if m.Open() {
				c.add(m)
			}
		}
		out[id] = c
	}
	return out, nil
}

func (c *CarriedOverDTO) add(m issue.HistMember) {
	c.Tasks++
	if m.Points != nil {
		c.Points += *m.Points
	}
}

// nil for a sprint that is not closed
func (s *SprintService) CarriedOver(ctx context.Context, sp *SprintDTO) (*CarriedOverDTO, error) {
	if sp.State != "closed" {
		return nil, nil
	}
	by, err := s.repo.ClosedMembers(ctx, sp.ID)
	if err != nil {
		return nil, err
	}
	out := &CarriedOverDTO{Keys: []string{}}
	var ids []int64
	for _, m := range by[sp.ID] {
		if !m.Open() {
			continue
		}
		ids = append(ids, m.TaskID)
		out.add(m)
	}
	if len(ids) == 0 {
		return out, nil
	}
	ts, err := s.tasks.List(ctx, store.Filter{IDs: ids, Sort: "rank"})
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		out.Keys = append(out.Keys, t.Handle())
	}
	return out, nil
}
