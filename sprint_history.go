package main

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
)

// Закрытый спринт как история. Состав замороженного — sprint_tasks (сделанное и отменённое, с SP
// на момент закрытия); хвост, уехавший при завершении, туда не попадает и восстанавливается из
// журнала задач: событие «Sprint: <имя> → …» с пометкой завершения. SP хвоста — текущие.

// histMember — задача закрытого спринта на момент закрытия.
type histMember struct {
	SprintID, TaskID int64
	Points           *int
	Category         string
	Tail             bool // не сделано при закрытии и ушло дальше
}

func (m histMember) done() bool      { return !m.Tail && m.Category == "done" }
func (m histMember) cancelled() bool { return !m.Tail && m.Category == "cancelled" }

// tailSprintName — имя спринта из события завершения, в котором задача уехала дальше; иначе пусто.
// Событие лежит либо само (ev.chg), либо частью склейки со сменой статуса (ev.join).
func tailSprintName(key, argsJSON string) string {
	var args []any
	if json.Unmarshal([]byte(argsJSON), &args) != nil {
		return ""
	}
	chg := func(a []any) string {
		if len(a) < 4 {
			return ""
		}
		f, _ := a[0].(map[string]any)
		name, _ := a[1].(string)
		why, _ := json.Marshal(a[3])
		if f["$"] == "f" && f["v"] == "Sprint" && strings.Contains(string(why), `"ev.why_sprint_done"`) {
			return name
		}
		return ""
	}
	if key == "ev.chg" {
		return chg(args)
	}
	for _, p := range args {
		if m, _ := p.(map[string]any); m != nil && m["k"] == "ev.chg" {
			if a, _ := m["a"].([]any); a != nil {
				if n := chg(a); n != "" {
					return n
				}
			}
		}
	}
	return ""
}

// histMembers — состав закрытых спринтов (sprintID 0 — всех) двумя запросами. Видны только задачи,
// доступные принципалу; удалённая задача остаётся в замороженном составе, но не у ограниченных.
func (s *Store) histMembers(ctx context.Context, sprints []*Sprint, sprintID int64) ([]histMember, error) {
	where, args := ``, []any(nil)
	if sprintID != 0 {
		where, args = ` AND m.sprint_id = ?`, []any{sprintID}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT m.sprint_id, m.task_id, m.points, m.category FROM sprint_tasks m WHERE 1 = 1`+where+andTaskVis(ctx), args...)
	if err != nil {
		return nil, err
	}
	var out []histMember
	for rows.Next() {
		var m histMember
		var pts *int
		if err := rows.Scan(&m.SprintID, &m.TaskID, &pts, &m.Category); err != nil {
			rows.Close()
			return nil, err
		}
		m.Points = pts
		out = append(out, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	byName := map[string]int64{}
	for _, sp := range sprints {
		if sp.State == "closed" && (sprintID == 0 || sp.ID == sprintID) {
			byName[sp.Name] = sp.ID
		}
	}
	if len(byName) == 0 {
		return out, nil
	}
	cond := ``
	if c := visLit(ctx, "t.project"); c != "" {
		cond = ` AND ` + c
	}
	rows, err = s.db.QueryContext(ctx, `SELECT e.task_id, e.key, e.args, t.points FROM entries e JOIN tasks t ON t.id = e.task_id
		WHERE e.kind = 'event' AND e.args LIKE '%ev.why\_sprint\_done%' ESCAPE '\'`+cond)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[[2]int64]bool{}
	for rows.Next() {
		var tid int64
		var key, argsJSON string
		var pts *int
		if err := rows.Scan(&tid, &key, &argsJSON, &pts); err != nil {
			return nil, err
		}
		sid, ok := byName[tailSprintName(key, argsJSON)]
		if !ok || seen[[2]int64{sid, tid}] {
			continue
		}
		seen[[2]int64{sid, tid}] = true
		out = append(out, histMember{SprintID: sid, TaskID: tid, Points: pts, Category: "open", Tail: true})
	}
	return out, rows.Err()
}

// applyHist пересчитывает сводку спринта по его составу: тут и хвост, и только видимое.
func applyHist(sp *Sprint, ms []histMember) {
	sp.Tasks, sp.Done, sp.Points, sp.DonePoints, sp.Unestimated = 0, 0, 0, 0, 0
	for _, m := range ms {
		if m.SprintID != sp.ID || m.cancelled() {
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

// ClosedSprint — закрытый спринт в списке: сводка и, при поиске, найденные в нём задачи.
type ClosedSprint struct {
	*Sprint
	Hits []*Task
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
// и цели (в Go: lower() SQLite не знает кириллицы) и по задачам состава (ключ, номер, текст).
func (s *Store) ClosedSprints(ctx context.Context, q string) ([]*ClosedSprint, error) {
	all, err := s.Sprints(ctx, true)
	if err != nil {
		return nil, err
	}
	closed := closedSprintsOf(all)
	ms, err := s.histMembers(ctx, all, 0)
	if err != nil {
		return nil, err
	}
	out := make([]*ClosedSprint, 0, len(closed))
	for _, sp := range closed {
		applyHist(sp, ms)
		out = append(out, &ClosedSprint{Sprint: sp})
	}
	q = strings.TrimSpace(q)
	if q == "" {
		return out, nil
	}
	lq := strings.ToLower(q)
	ids := make([]int64, 0, len(ms))
	for _, m := range ms {
		ids = append(ids, m.TaskID)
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
		for _, m := range ms {
			if t := found[m.TaskID]; t != nil && m.SprintID == cs.ID && !m.cancelled() {
				cs.Hits = append(cs.Hits, t)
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
	Points *int  // SP на момент закрытия (у хвоста — текущие)
	Done   bool
	Tail   bool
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
		return nil, notFound("err.nf.sprint_id", id)
	}
	ms, err := s.histMembers(ctx, all, id)
	if err != nil {
		return nil, err
	}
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
		if f.any() && !f.admits(t, match, f.Q != "") {
			continue
		}
		row := &HistRow{ID: m.TaskID, Task: t, Points: m.Points, Done: m.done(), Tail: m.Tail, Cancel: m.cancelled()}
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
func (f HistFilter) admits(t *Task, match map[int64]bool, q bool) bool {
	if t == nil {
		return false
	}
	switch {
	case q && !match[t.ID]:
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
