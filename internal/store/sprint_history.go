package store

import (
	"context"
	"sort"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Закрытый спринт как история. Состав замораживается при завершении целиком (sprint_tasks: задача,
// SP и категория на тот момент, включая хвост, уехавший дальше), поэтому читать надо только его.

// histMember — задача закрытого спринта на момент закрытия.
type histMember struct {
	SprintID, TaskID int64
	Points           *int
	Category         string
}

func (m histMember) done() bool { return m.Category == "done" }

func (m histMember) cancelled() bool { return m.Category == "cancelled" }

func (m histMember) open() bool { return !m.done() && !m.cancelled() }

// histMembers — состав закрытых спринтов (sprintID 0 — всех) одним запросом. Видны только задачи,
// доступные принципалу; удалённая задача остаётся в составе, но не у ограниченных.
func (s *Store) histMembers(ctx context.Context, sprintID int64) (map[int64][]histMember, error) {
	where, args := ``, []any(nil)
	if sprintID != 0 {
		where, args = ` AND m.sprint_id = ?`, []any{sprintID}
	}
	// #nosec G202 -- where — константа с плейсхолдером, AndTaskVis вписывает слаги
	rows, err := s.DB.QueryContext(ctx, `SELECT m.sprint_id, m.task_id, m.points, m.category FROM sprint_tasks m WHERE 1 = 1`+where+AndTaskVis(ctx), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]histMember{}
	for rows.Next() {
		var m histMember
		var pts *int
		if err := rows.Scan(&m.SprintID, &m.TaskID, &pts, &m.Category); err != nil {
			return nil, err
		}
		m.Points = pts
		out[m.SprintID] = append(out[m.SprintID], m)
	}
	return out, rows.Err()
}

// applyHist пересчитывает сводку спринта по его составу — только видимое принципалу; отменённые не в счёте.
func applyHist(sp *Sprint, ms []histMember) {
	sp.Tasks, sp.Done, sp.Points, sp.DonePoints, sp.Unestimated = 0, 0, 0, 0, 0
	for _, m := range ms {
		if m.cancelled() {
			continue
		}
		sp.Tasks++
		pts := 0
		if m.Points != nil {
			pts = *m.Points
		} else {
			sp.Unestimated++
		}
		sp.Points += pts
		if m.done() {
			sp.Done++
			sp.DonePoints += pts
		}
	}
}

// histHitsMax — сколько найденных задач показывать у спринта; остальные — «ещё N».
const histHitsMax = 5

// ClosedHit — найденная задача и её исход в этом спринте.
type ClosedHit struct {
	Task *Task
	Done bool
}

// ClosedSprint — закрытый спринт в списке: сводка и, при поиске, найденные в нём задачи.
type ClosedSprint struct {
	*Sprint
	Hits []ClosedHit
	More int  // найдено сверх histHitsMax
	Hit  bool // совпало название или цель
}

// closedSprintsOf — закрытые из общего списка, свежие сверху (порядок задаёт запрос).
func closedSprintsOf(all []*Sprint) []*Sprint {
	var out []*Sprint
	for _, sp := range all {
		if sp.State == "closed" {
			out = append(out, sp)
		}
	}
	return out
}

// ClosedSprints — закрытые спринты со сводкой по составу. q — поиск без учёта регистра по названию
// и цели (в Go: lower() SQLite не знает кириллицы) и по задачам состава (ключ, номер, текст),
// отменённые тоже.
func (s *Store) ClosedSprints(ctx context.Context, q string) ([]*ClosedSprint, error) {
	all, err := s.Sprints(ctx, true)
	if err != nil {
		return nil, err
	}
	closed := closedSprintsOf(all)
	by, err := s.histMembers(ctx, 0)
	if err != nil {
		return nil, err
	}
	out := make([]*ClosedSprint, 0, len(closed))
	for _, sp := range closed {
		applyHist(sp, by[sp.ID])
		out = append(out, &ClosedSprint{Sprint: sp})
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
	found := map[int64]*Task{}
	if len(ids) > 0 {
		ts, err := s.List(ctx, Filter{IDs: ids, Q: q})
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
					cs.Hits = append(cs.Hits, ClosedHit{t, m.done()})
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

// HistRow — строка задачи на странице закрытого спринта.
type HistRow struct {
	ID     int64
	Task   *Task // nil — задача удалена
	Points *int  // SP на момент закрытия
	Done   bool
	Open   bool // не закончена при закрытии и ушла дальше
	Cancel bool
}

// HistFilter — отбор на странице спринта; пустые поля не применяются.
type HistFilter struct {
	Q, Project, Assignee, Type string
}

func (f HistFilter) any() bool {
	return f.Q != "" || f.Project != "" || f.Assignee != "" || f.Type != ""
}

// SprintHistory — страница закрытого спринта: сам спринт (сводка по составу), соседи по порядку
// закрытия, все закрытые для выбора и две группы строк (после отбора).
type SprintHistory struct {
	Sprint                           *Sprint
	Prev, Next                       *Sprint // Prev — закрытый раньше, Next — позже
	Closed                           []*Sprint
	Done, Undone                     []*HistRow
	Total                            int // состав без отбора, без отменённых
	Shown                            int
	DoneN, DoneSP, UndoneN, UndoneSP int // по строкам после отбора
	UndoneCancelled                  int // отменённые в «Не сделано»: в счёт не входят
}

// SprintHistory собирает страницу закрытого спринта; не закрытый отдаёт как «не найден».
func (s *Store) SprintHistory(ctx context.Context, id int64, f HistFilter) (*SprintHistory, error) {
	all, err := s.Sprints(ctx, true)
	if err != nil {
		return nil, err
	}
	h := &SprintHistory{Closed: closedSprintsOf(all)}
	for i, sp := range h.Closed {
		if sp.ID == id {
			h.Sprint = sp
			if i > 0 {
				h.Next = h.Closed[i-1]
			}
			if i+1 < len(h.Closed) {
				h.Prev = h.Closed[i+1]
			}
		}
	}
	if h.Sprint == nil {
		return nil, i18n.NotFound("err.nf.sprint_id", id)
	}
	by, err := s.histMembers(ctx, id)
	if err != nil {
		return nil, err
	}
	ms := by[id]
	applyHist(h.Sprint, ms)
	ids := make([]int64, 0, len(ms))
	for _, m := range ms {
		ids = append(ids, m.TaskID)
	}
	tasks := map[int64]*Task{}
	if len(ids) > 0 {
		ts, err := s.List(ctx, Filter{IDs: ids})
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			tasks[t.ID] = t
		}
	}
	var match map[int64]bool
	if f.Q != "" && len(ids) > 0 {
		ts, err := s.List(ctx, Filter{IDs: ids, Q: f.Q})
		if err != nil {
			return nil, err
		}
		match = map[int64]bool{}
		for _, t := range ts {
			match[t.ID] = true
		}
	}
	sort.SliceStable(ms, func(i, j int) bool { return taskRank(tasks[ms[i].TaskID]) < taskRank(tasks[ms[j].TaskID]) })
	for _, m := range ms {
		t := tasks[m.TaskID]
		if !m.cancelled() {
			h.Total++
		}
		if f.any() && !f.admits(t, match) {
			continue
		}
		row := &HistRow{ID: m.TaskID, Task: t, Points: m.Points, Done: m.done(), Open: m.open(), Cancel: m.cancelled()}
		if !m.cancelled() {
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

// taskRank — порядок строк: по рангу задачи, удалённые в конце.
func taskRank(t *Task) string {
	if t == nil {
		return "\xff"
	}
	return t.Rank
}

// admits — строка проходит отбор. Удалённая задача (nil) не отвечает ни на какой отбор.
func (f HistFilter) admits(t *Task, match map[int64]bool) bool {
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

// histCounts — число задач и SP группы без отменённых.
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
