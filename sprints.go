package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Спринты. Один на все проекты: planned → active → closed, идущий на всю доску один
// (уникальный индекс); задача — не более чем в одном. После каждой записи
// (Store.write) пересчитывается строка burndown за сегодня, поэтому его кормит любой
// путь записи.

type Sprint struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Goal        string `json:"goal"`
	State       string `json:"state"` // planned | active | closed
	StartDate   string `json:"start_date,omitempty"`
	EndDate     string `json:"end_date,omitempty"`
	Capacity    *int   `json:"capacity,omitempty"` // ёмкость, SP
	StartedAt   string `json:"started_at,omitempty"`
	CompletedAt string `json:"completed_at,omitempty"`
	Committed   *int   `json:"committed,omitempty"` // SP на момент старта
	// Сейчас: отменённые не считаются.
	Tasks       int  `json:"tasks"`
	Done        int  `json:"done"`
	Points      int  `json:"points"`
	DonePoints  int  `json:"done_points"`
	Unestimated int  `json:"unestimated"`
	DaysLeft    *int `json:"days_left,omitempty"`
}

// Over — запланировано больше ёмкости.
func (sp *Sprint) Over() bool { return sp.Capacity != nil && sp.Points > *sp.Capacity }

func (sp *Sprint) Percent() int {
	if sp.Points == 0 {
		return 0
	}
	return sp.DonePoints * 100 / sp.Points
}

// Состав спринта — sprint_members: у закрытого замороженный (sprint_tasks), у остальных — tasks.sprint.
func sprintColsFor(vis string) string {
	return `s.id, s.name, s.goal, s.state, s.start_date, s.end_date, s.capacity, s.started_at, s.completed_at, s.committed, s.scope_points,
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled'),
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category = 'done'),
	(SELECT COALESCE(SUM(m.points), 0) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled'),
	(SELECT COALESCE(SUM(m.points), 0) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category = 'done'),
	(SELECT COUNT(*) FROM sprint_members m WHERE m.sprint_id = s.id` + vis + ` AND m.category <> 'cancelled' AND m.points IS NULL)`
}

// Порядок: активный, запланированные по дате начала и заведению, закрытые — свежие сверху.
const sprintOrder = ` ORDER BY CASE s.state WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END,
	CASE WHEN s.state = 'closed' THEN s.completed_at END DESC, s.start_date IS NULL, s.start_date, s.id`

func (s *Store) scanSprints(q querier, where string, args ...any) ([]*Sprint, error) {
	return s.scanSprintsFor(context.Background(), q, where, args...)
}

// scanSprintsFor — спринты, где числа считаются только по задачам, видимым принципалу контекста.
func (s *Store) scanSprintsFor(ctx context.Context, q querier, where string, args ...any) ([]*Sprint, error) {
	vis, vargs := "", []any(nil)
	if cond, a := visSQL(ctx, "t.project"); cond != "" {
		vis, vargs = " AND m.task_id IN (SELECT t.id FROM tasks t WHERE "+cond+")", a
	}
	var all []any
	for i := 0; i < 5; i++ {
		all = append(all, vargs...)
	}
	rows, err := q.Query(`SELECT `+sprintColsFor(vis)+` FROM sprints s WHERE `+where+sprintOrder, append(all, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Sprint{}
	today := s.today()
	for rows.Next() {
		var sp Sprint
		var start, end, at, done sql.NullString
		var capa, comm, scope sql.NullInt64
		if err := rows.Scan(&sp.ID, &sp.Name, &sp.Goal, &sp.State, &start, &end, &capa, &at, &done, &comm, &scope,
			&sp.Tasks, &sp.Done, &sp.Points, &sp.DonePoints, &sp.Unestimated); err != nil {
			return nil, err
		}
		if sp.State == "closed" && scope.Valid && vis == "" {
			// Объём закрытого — каким он был при завершении, вместе с уехавшим хвостом.
			sp.Points = int(scope.Int64)
		}
		sp.StartDate, sp.EndDate, sp.StartedAt, sp.CompletedAt = start.String, end.String, at.String, done.String
		if capa.Valid {
			v := int(capa.Int64)
			sp.Capacity = &v
		}
		if comm.Valid && vis == "" { // обещанное и объём при завершении — суммы по всей доске
			v := int(comm.Int64)
			sp.Committed = &v
		}
		if sp.State == "active" && sp.EndDate != "" {
			d := daysBetween(today, sp.EndDate)
			sp.DaysLeft = &d
		}
		out = append(out, &sp)
	}
	return out, rows.Err()
}

func (s *Store) today() string { return s.now().Format(dateLayout) }

func daysBetween(a, b string) int {
	ta, _ := time.Parse(dateLayout, a)
	tb, _ := time.Parse(dateLayout, b)
	return int(tb.Sub(ta).Hours() / 24)
}

// Sprints — спринты доски; closed — и закрытые.
func (s *Store) Sprints(ctx context.Context, closed bool) ([]*Sprint, error) {
	where := `1 = 1`
	if !closed {
		where = `s.state <> 'closed'`
	}
	return s.scanSprintsFor(ctx, s.db, where)
}

// QuickSprint — куда «→ Sprint N» кладёт задачу одним щелчком: идущий спринт,
// а без него — ближайший запланированный. Без открытых спринтов — nil.
func (s *Store) QuickSprint(ctx context.Context) (*Sprint, error) {
	all, err := s.scanSprintsFor(ctx, s.db, `s.state <> 'closed'`)
	if err != nil || len(all) == 0 { // sprintOrder: идущий, затем запланированные по дате начала
		return nil, err
	}
	return all[0], nil
}

func sprintTx(s *Store, q querier, id int64) (*Sprint, error) {
	return sprintTxFor(context.Background(), s, q, id)
}

func sprintTxFor(ctx context.Context, s *Store, q querier, id int64) (*Sprint, error) {
	ss, err := s.scanSprintsFor(ctx, q, `s.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(ss) == 0 {
		return nil, notFound("sprint #%d", id)
	}
	return ss[0], nil
}

func (s *Store) Sprint(ctx context.Context, id int64) (*Sprint, error) { return sprintTxFor(ctx, s, s.db, id) }

// ActiveSprint — идущий спринт доски или nil.
func (s *Store) ActiveSprint(ctx context.Context) (*Sprint, error) {
	ss, err := s.scanSprintsFor(ctx, s.db, `s.state = 'active'`)
	if err != nil || len(ss) == 0 {
		return nil, err
	}
	return ss[0], nil
}

// SprintInput — создание и правка; nil — не трогать. Capacity 0 — снять.
type SprintInput struct {
	Name      *string `json:"name"`
	Goal      *string `json:"goal"`
	StartDate *string `json:"start_date"`
	EndDate   *string `json:"end_date"`
	Capacity  *int    `json:"capacity"`
	Author    string  `json:"author"`
}

// sprintNameMax — предел имени спринта, как в CHECK таблицы sprints.
const sprintNameMax = 60

func checkSprintName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", invalid("empty sprint name")
	}
	if n := utf8.RuneCountInString(v); n > sprintNameMax {
		return "", invalid("sprint name is %d characters: at most %d allowed", n, sprintNameMax)
	}
	if _, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
		return "", invalid("sprint name %q is digits only: add a word (Sprint %s)", v, strings.TrimPrefix(v, "#"))
	}
	if reservedName(v) {
		return "", invalid("sprint name %q is reserved: sprint and move_to use it to mean a choice, not a sprint", v)
	}
	return v, nil
}

// nextSprintName — первое свободное «Sprint N» начиная с числа спринтов + 1:
// после удаления запланированного счёт мог совпасть с занятым именем.
func nextSprintName(q interface {
	QueryRow(string, ...any) *sql.Row
}) string {
	var n, dup int
	q.QueryRow(`SELECT COUNT(*) FROM sprints`).Scan(&n)
	for n++; ; n++ {
		name := fmt.Sprintf("Sprint %d", n)
		q.QueryRow(`SELECT COUNT(*) FROM sprints WHERE name = ?`, name).Scan(&dup)
		if dup == 0 {
			return name
		}
	}
}

// insertSprintTx заводит спринт в открытой транзакции: общий путь POST /api/sprints и завершения с new_sprint.
func (s *Store) insertSprintTx(tx *sql.Tx, in SprintInput, author string) (int64, error) {
	name := ""
	if in.Name != nil {
		name = *in.Name
	}
	if strings.TrimSpace(name) == "" {
		name = nextSprintName(tx)
	}
	name, err := checkSprintName(name)
	if err != nil {
		return 0, err
	}
	var dup int
	tx.QueryRow(`SELECT COUNT(*) FROM sprints WHERE name = ?`, name).Scan(&dup)
	if dup > 0 {
		return 0, fmt.Errorf("%w: sprint %q already exists", ErrConflict, name)
	}
	sp := Sprint{}
	if err := applySprintInput(&sp, in); err != nil {
		return 0, err
	}
	id, err := insertID(tx, `INSERT INTO sprints(name, goal, start_date, end_date, capacity, created_at) VALUES (?,?,?,?,?,?)`,
		name, sp.Goal, nullStr(sp.StartDate), nullStr(sp.EndDate), sp.Capacity, s.stamp())
	if err != nil {
		return 0, err
	}
	return id, s.audit(tx, author, sprintSubject(id), fmt.Sprintf("Спринт «%s» заведён", name))
}

func (s *Store) CreateSprint(ctx context.Context, in SprintInput) (*Sprint, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = s.insertSprintTx(tx, in, in.Author)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func sprintSubject(id int64) string { return "sprint:" + strconv.FormatInt(id, 10) }

// applySprintInput переносит цель, даты и ёмкость в sp с проверкой; список изменений — для журнала.
func applySprintInput(sp *Sprint, in SprintInput) error {
	_, err := sprintChanges(sp, in)
	return err
}

func sprintChanges(sp *Sprint, in SprintInput) ([]string, error) {
	var ch []string
	if in.Goal != nil {
		g := strings.TrimSpace(*in.Goal)
		if len(g) > 2000 {
			return nil, invalid("sprint goal is longer than 2000 bytes")
		}
		if g != sp.Goal {
			ch = append(ch, "цель")
			sp.Goal = g
		}
	}
	for _, d := range []struct {
		in   *string
		cur  *string
		what string
	}{{in.StartDate, &sp.StartDate, "начало"}, {in.EndDate, &sp.EndDate, "конец"}} {
		if d.in == nil {
			continue
		}
		v := strings.TrimSpace(*d.in)
		if err := checkDue(v); err != nil {
			return nil, invalid("date %q: expected YYYY-MM-DD", v)
		}
		if v != *d.cur {
			ch = append(ch, fmt.Sprintf("%s %s → %s", d.what, optStr(*d.cur), optStr(v)))
			*d.cur = v
		}
	}
	if sp.StartDate != "" && sp.EndDate != "" && sp.StartDate > sp.EndDate {
		return nil, invalid("start %s is later than end %s", sp.StartDate, sp.EndDate)
	}
	if in.Capacity != nil {
		var v *int
		if *in.Capacity < 0 || *in.Capacity > 1000 {
			return nil, invalid("capacity %d SP: from 1 to 1000, 0 clears it", *in.Capacity)
		}
		if *in.Capacity > 0 {
			c := *in.Capacity
			v = &c
		}
		if optInt(v) != optInt(sp.Capacity) {
			ch = append(ch, fmt.Sprintf("ёмкость %s → %s SP", optInt(sp.Capacity), optInt(v)))
			sp.Capacity = v
		}
	}
	return ch, nil
}

// sprintWritable — спринт есть и не закрыт.
func sprintWritable(s *Store, tx *sql.Tx, id int64) (*Sprint, error) {
	sp, err := sprintTx(s, tx, id)
	if err != nil {
		return nil, err
	}
	if sp.State == "closed" {
		return nil, invalid("sprint \"%s\" was closed %s — it cannot be changed", sp.Name, sp.CompletedAt)
	}
	return sp, nil
}

func (s *Store) UpdateSprint(ctx context.Context, id int64, in SprintInput) (*Sprint, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		sp, err := sprintWritable(s, tx, id)
		if err != nil {
			return err
		}
		old := sp.Name
		// У идущего спринта начало — факт, а конец — обязателен: иначе
		// burndown начинался бы в будущем или схлопывался в один день.
		if sp.State == "active" {
			if in.StartDate != nil && strings.TrimSpace(*in.StartDate) != sp.StartDate {
				return invalid("sprint \"%s\" has been running since %s: the start of a running sprint cannot be changed", sp.Name, sp.StartDate)
			}
			if in.EndDate != nil && strings.TrimSpace(*in.EndDate) == "" {
				return invalid("the running sprint \"%s\" must have an end — it can be moved but not cleared", sp.Name)
			}
		}
		ch, err := sprintChanges(sp, in)
		if err != nil {
			return err
		}
		if in.Name != nil {
			n, err := checkSprintName(*in.Name)
			if err != nil {
				return err
			}
			if n != sp.Name {
				var dup int
				tx.QueryRow(`SELECT COUNT(*) FROM sprints WHERE name = ? AND id <> ?`, n, id).Scan(&dup)
				if dup > 0 {
					return fmt.Errorf("%w: sprint %q already exists", ErrConflict, n)
				}
				ch = append(ch, fmt.Sprintf("имя «%s» → «%s»", sp.Name, n))
				sp.Name = n
			}
		}
		if len(ch) == 0 {
			return nil
		}
		if _, err := tx.Exec(`UPDATE sprints SET name = ?, goal = ?, start_date = ?, end_date = ?, capacity = ? WHERE id = ?`,
			sp.Name, sp.Goal, nullStr(sp.StartDate), nullStr(sp.EndDate), sp.Capacity, id); err != nil {
			return err
		}
		return s.audit(tx, in.Author, sprintSubject(id), "Спринт «"+old+"»: "+strings.Join(ch, ", "))
	})
	if err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

// StartSprint запускает запланированный спринт. Даты: начало — сегодня,
// если не задано; конец — через две недели, если не задан.
func (s *Store) StartSprint(ctx context.Context, id int64, in SprintInput) (*Sprint, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	author := authorOr(in.Author)
	err := s.write(ctx, func(tx *sql.Tx) error {
		sp, err := sprintWritable(s, tx, id)
		if err != nil {
			return err
		}
		if sp.State != "planned" {
			return invalid("sprint \"%s\" is already running", sp.Name)
		}
		var other string
		if err := tx.QueryRow(`SELECT name FROM sprints WHERE state = 'active'`).Scan(&other); err == nil {
			return fmt.Errorf("%w: sprint \"%s\" is already running — complete it first", ErrConflict, other)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		in.Name = nil
		if _, err := sprintChanges(sp, in); err != nil {
			return err
		}
		today := s.today()
		// Старт раньше плановой даты — сегодня: иначе burndown начинался бы в будущем.
		if sp.StartDate == "" || sp.StartDate > today {
			sp.StartDate = today
		}
		if sp.EndDate == "" {
			t, _ := time.Parse(dateLayout, sp.StartDate)
			sp.EndDate = t.AddDate(0, 0, 14).Format(dateLayout)
		}
		if sp.EndDate < sp.StartDate {
			return invalid("sprint end %s is earlier than its start %s", sp.EndDate, sp.StartDate)
		}
		if _, err := tx.Exec(`UPDATE sprints SET state = 'active', started_at = ?, start_date = ?, end_date = ?, goal = ?, capacity = ?, committed = ? WHERE id = ?`,
			s.stamp(), sp.StartDate, sp.EndDate, sp.Goal, sp.Capacity, sp.Points, id); err != nil {
			return err
		}
		msg := fmt.Sprintf("Спринт «%s» начат: %s — %s, обязательство %d SP", sp.Name, sp.StartDate, sp.EndDate, sp.Points)
		if sp.Capacity != nil {
			msg += fmt.Sprintf(" при ёмкости %d", *sp.Capacity)
		}
		if sp.Unestimated > 0 {
			msg += fmt.Sprintf(", без оценки задач: %d", sp.Unestimated)
		}
		return s.audit(tx, author, sprintSubject(id), msg)
	})
	if err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

// CompleteInput — куда незакрытые: "next" — ближайший запланированный, "new" —
// новый спринт, "backlog" — вне спринта, или номер/имя запланированного спринта.
type CompleteInput struct {
	MoveTo string `json:"move_to"`
	Author string `json:"author"`
	// NewSprint — при move_to=new: имя, цель, даты и ёмкость нового спринта вместо «<имя> (continued)».
	NewSprint *SprintInput `json:"new_sprint,omitempty"`
}

type CompleteResult struct {
	Sprint  *Sprint `json:"sprint"`
	Moved   []Ref   `json:"moved"`
	MovedTo string  `json:"moved_to,omitempty"` // имя спринта или пусто — бэклог
}

func (s *Store) nextSprint(q querier, sp *Sprint) (*Sprint, error) {
	ss, err := s.scanSprints(q, `s.state = 'planned' AND s.id <> ?`, sp.ID)
	if err != nil || len(ss) == 0 {
		return nil, err
	}
	return ss[0], nil
}

func (s *Store) CompleteSprint(ctx context.Context, id int64, in CompleteInput) (*CompleteResult, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	author := authorOr(in.Author)
	res := &CompleteResult{Moved: []Ref{}}
	err := s.write(ctx, func(tx *sql.Tx) error {
		sp, err := sprintWritable(s, tx, id)
		if err != nil {
			return err
		}
		if sp.State != "active" {
			return invalid("sprint \"%s\" is not running — only the active one can be completed", sp.Name)
		}
		open, err := refsTx(tx, `t.sprint = ? AND st.category NOT IN ('done', 'cancelled')`, id)
		if err != nil {
			return err
		}
		// Последняя точка burndown — до закрытия, пока спринт активен.
		if err := s.snapBurndown(tx); err != nil {
			return err
		}
		var target *Sprint
		choice := strings.TrimSpace(in.MoveTo)
		if len(open) > 0 {
			switch strings.ToLower(choice) {
			case "":
				hint := "new — a new sprint, backlog — the backlog"
				if nx, _ := s.nextSprint(tx, sp); nx != nil {
					hint = fmt.Sprintf("next — to \"%s\", %s", nx.Name, hint)
				}
				return &ConfirmError{Msg: fmt.Sprintf("sprint \"%s\" has %d unfinished issues — choose where they go: %s, or the number/name of a planned sprint",
					sp.Name, len(open), hint), Tasks: open, Count: len(open)}
			case "backlog", "none":
			case "next":
				if target, err = s.nextSprint(tx, sp); err != nil {
					return err
				}
				if target == nil {
					return invalid("no planned sprint: move_to=new creates one, backlog sends the tail to the backlog")
				}
			case "new":
				if in.NewSprint != nil && in.NewSprint.Name != nil && strings.TrimSpace(*in.NewSprint.Name) != "" {
					nid, err := s.insertSprintTx(tx, *in.NewSprint, author)
					if err != nil {
						return err
					}
					if target, err = sprintTx(s, tx, nid); err != nil {
						return err
					}
					break
				}
				// Основа имени укорачивается: «<имя> (продолжение N)» обязано
				// влезть в 60 символов, иначе CHECK базы давал 500.
				base := sp.Name
				if r := []rune(base); len(r) > sprintNameMax-len([]rune(" (continued 999)")) {
					base = strings.TrimSpace(string(r[:sprintNameMax-len([]rune(" (continued 999)"))-1])) + "…"
				}
				name := base + " (continued)"
				for i := 2; ; i++ {
					var n int
					if err := tx.QueryRow(`SELECT COUNT(*) FROM sprints WHERE name = ?`, name).Scan(&n); err != nil {
						return err
					}
					if n == 0 {
						break
					}
					name = fmt.Sprintf("%s (continued %d)", base, i)
				}
				if _, err := checkSprintName(name); err != nil {
					return err
				}
				r, err := insertID(tx, `INSERT INTO sprints(name, goal, capacity, created_at) VALUES (?,?,?,?)`,
					name, sp.Goal, sp.Capacity, s.stamp())
				if err != nil {
					return err
				}
				nid := r
				if target, err = sprintTx(s, tx, nid); err != nil {
					return err
				}
				if err := s.audit(tx, author, sprintSubject(nid), fmt.Sprintf("Спринт «%s» заведён для хвоста «%s»", name, sp.Name)); err != nil {
					return err
				}
			default:
				tid, err := resolveSprint(tx, choice)
				if err != nil {
					return err
				}
				if tid == nil || *tid == id {
					return invalid("unfinished issues cannot stay in the sprint being completed")
				}
				if target, err = sprintTx(s, tx, *tid); err != nil {
					return err
				}
				if target.State != "planned" {
					return invalid("sprint \"%s\" is not planned — the tail moves to a planned one, a new one, or the backlog", target.Name)
				}
			}
		}
		for _, t := range open {
			var to *int64
			name := "бэклог"
			if target != nil {
				to, name = &target.ID, "«"+target.Name+"»"
			}
			if _, err := tx.Exec(`UPDATE tasks SET sprint = ?, updated_at = ? WHERE id = ?`, to, s.stamp(), t.ID); err != nil {
				return err
			}
			msg := fmt.Sprintf("Спринт: %s → %s (завершён «%s»)", sp.Name, strings.Trim(name, "«»"), sp.Name)
			// Хвост в бэклог — по правилу «спринт ⇔ статус», где процесс пускает
			// (To Do → Backlog); начатая работа статус сохраняет: завершение
			// спринта из-за неё не отказывают.
			if to == nil {
				var tproj string
				if err := tx.QueryRow(`SELECT COALESCE(project, '') FROM tasks WHERE id = ?`, t.ID).Scan(&tproj); err != nil {
					return err
				}
				wf, err := workflowOf(tx, tproj)
				if err != nil {
					return err
				}
				if st, err := sprintMoveStatus(wf, &Task{ID: t.ID, Status: t.Status, StatusLabel: t.StatusLabel, Category: t.Category}, nil); err == nil && st != "" {
					if _, err := tx.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, st, t.ID); err != nil {
						return err
					}
					msg += fmt.Sprintf(", Статус: %s → %s", t.StatusLabel, wf.Status(st).Label)
				}
			}
			if err := s.logTx(tx, t.ID, "event", author, msg); err != nil {
				return err
			}
		}
		res.Moved = open
		if target != nil {
			res.MovedTo = target.Name
		}
		// Состав замораживается: что осталось в спринте (сделанное и
		// отменённое), с SP и категорией на момент завершения.
		if _, err := tx.Exec(`INSERT INTO sprint_tasks(sprint_id, task_id, points, category)
			SELECT t.sprint, t.id, t.points, st.category FROM tasks t JOIN task_state st ON st.task_id = t.id
			WHERE t.sprint = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE sprints SET state = 'closed', completed_at = ?, scope_points = ? WHERE id = ?`, s.stamp(), sp.Points, id); err != nil {
			return err
		}
		committed := 0
		if sp.Committed != nil {
			committed = *sp.Committed
		}
		msg := fmt.Sprintf("Спринт «%s» завершён: сделано %d SP из %d (обязательство %d)", sp.Name, sp.DonePoints, sp.Points, committed)
		if len(open) > 0 {
			dest := "в бэклог"
			if target != nil {
				dest = "в «" + target.Name + "»"
			}
			msg += fmt.Sprintf("; незакрытые (%d) — %s", len(open), dest)
		}
		return s.audit(tx, author, sprintSubject(id), msg)
	})
	if err != nil {
		return nil, err
	}
	if res.Sprint, err = s.Sprint(ctx, id); err != nil {
		return nil, err
	}
	return res, nil
}

// DeleteSprint удаляет запланированный спринт; задачи из него уходят в бэклог
// (с подтверждением числа и событием на каждой). Идущий и закрытый не удаляют.
func (s *Store) DeleteSprint(ctx context.Context, id int64, confirm int, author string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	author = authorOr(author)
	return s.write(ctx, func(tx *sql.Tx) error {
		sp, err := sprintWritable(s, tx, id)
		if err != nil {
			return err
		}
		if sp.State != "planned" {
			return invalid("sprint \"%s\" is running — it is completed, not deleted", sp.Name)
		}
		tasks, err := refsTx(tx, `t.sprint = ?`, id)
		if err != nil {
			return err
		}
		if len(tasks) > 0 && confirm != len(tasks) {
			return &ConfirmError{Msg: fmt.Sprintf("sprint \"%s\" has %d issues — they will go to the backlog; repeat with confirm=%d",
				sp.Name, len(tasks), len(tasks)), Tasks: tasks, Count: len(tasks)}
		}
		for _, t := range tasks {
			msg := "Спринт: " + sp.Name + " → бэклог (спринт удалён)"
			// Как при завершении спринта: правило «спринт ⇔ статус», где процесс пускает.
			var tproj string
			if err := tx.QueryRow(`SELECT COALESCE(project, '') FROM tasks WHERE id = ?`, t.ID).Scan(&tproj); err != nil {
				return err
			}
			wf, err := workflowOf(tx, tproj)
			if err != nil {
				return err
			}
			if st, err := sprintMoveStatus(wf, &Task{ID: t.ID, Status: t.Status, StatusLabel: t.StatusLabel, Category: t.Category}, nil); err == nil && st != "" {
				if _, err := tx.Exec(`UPDATE tasks SET status = ? WHERE id = ?`, st, t.ID); err != nil {
					return err
				}
				msg += fmt.Sprintf(", Статус: %s → %s", t.StatusLabel, wf.Status(st).Label)
			}
			if err := s.touchLog(tx, t.ID, author, msg); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE tasks SET sprint = NULL WHERE sprint = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM sprints WHERE id = ?`, id); err != nil {
			return err
		}
		return s.audit(tx, author, sprintSubject(id), fmt.Sprintf("Спринт «%s» удалён, задач в бэклог: %d", sp.Name, len(tasks)))
	})
}

// resolveSprint — спринт по номеру, имени или слову: "current" ("active") — идущий,
// "next" — ближайший запланированный. "", "0", "none", "backlog" — вне спринта.
func resolveSprint(q querier, ref string) (*int64, error) {
	ref = strings.TrimSpace(ref)
	switch strings.ToLower(ref) {
	case "", "0", "none", "-", "backlog":
		return nil, nil
	}
	var id int64
	var state string
	var err error
	openNames := func() string {
		names, _ := stringList(q, `SELECT name FROM sprints WHERE state <> 'closed' ORDER BY id`)
		return optStr(strings.Join(names, ", "))
	}
	if strings.EqualFold(ref, "active") || strings.EqualFold(ref, "current") {
		err = q.QueryRow(`SELECT id, state FROM sprints WHERE state = 'active'`).Scan(&id, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, invalid("there is no active sprint; open sprints: %s", openNames())
		}
	} else if strings.EqualFold(ref, "next") {
		// Ближайший запланированный: по дате начала, без даты — в конце, затем по номеру.
		err = q.QueryRow(`SELECT id, state FROM sprints WHERE state = 'planned'
			ORDER BY start_date IS NULL, start_date, id LIMIT 1`).Scan(&id, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, invalid("there is no planned sprint; open sprints: %s", openNames())
		}
	} else if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		err = q.QueryRow(`SELECT id, state FROM sprints WHERE id = ?`, n).Scan(&id, &state)
	} else {
		err = q.QueryRow(`SELECT id, state FROM sprints WHERE name = ?`, ref).Scan(&id, &state)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalid("sprint %q not found; open sprints: %s (list_sprints / GET /api/sprints)", ref, openNames())
	}
	if err != nil {
		return nil, err
	}
	if state == "closed" {
		return nil, invalid("sprint #%d is closed — issues cannot be added to it", id)
	}
	return &id, nil
}

// sprintMoveStatus — правило «спринт ⇔ статус», одно на все пути (интерфейс, REST, MCP,
// пакет, создание); вызывается, когда спринт сменился, а статус явно не задан. Задача
// из бэклога с новым спринтом встаёт в первый active-статус, куда пускает процесс;
// со снятым спринтом уходит в бэклог по правилам процесса; из идущего спринта
// сделанную не вынуть. "" — статус не меняется.
func sprintMoveStatus(wf *Workflow, t *Task, to *int64) (string, error) {
	if isClosed(t.Category) {
		if t.SprintState == "active" {
			return "", invalid("%s is %s: finished work stays in its sprint", t.Handle(), t.StatusLabel)
		}
		return "", nil
	}
	if to != nil {
		if t.Category != "backlog" {
			return "", nil
		}
		// Только очередь (To Do — взята, но не начата): работу правило
		// не начинает. Процесс без статуса-очереди оставляет статус как есть.
		return wf.SprintEnterStatus(t.Status), nil
	}
	if t.Category == "backlog" {
		return "", nil
	}
	key, hint := wf.SprintLeaveStatus(t.Status)
	if key != "" {
		return key, nil
	}
	if hint != nil {
		return "", invalid("%s is %s: move it to %s first", t.Handle(), t.StatusLabel, hint.Label)
	}
	return "", invalid("%s is %s: the workflow has no way back to the backlog", t.Handle(), t.StatusLabel)
}

// sprintRef — номер спринта по номеру, имени или слову active (для MCP).
func (s *Store) sprintRef(ctx context.Context, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if n, err := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); err == nil {
		if _, err := s.Sprint(ctx, n); err != nil {
			return 0, err
		}
		return n, nil
	}
	var id int64
	q := `SELECT id FROM sprints WHERE name = ?`
	args := []any{ref}
	if strings.EqualFold(ref, "active") || strings.EqualFold(ref, "current") {
		q, args = `SELECT id FROM sprints WHERE state = 'active'`, nil
	}
	if strings.EqualFold(ref, "next") {
		q, args = `SELECT id FROM sprints WHERE state = 'planned' ORDER BY start_date IS NULL, start_date, id LIMIT 1`, nil
	}
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, notFound("sprint %q", ref)
	}
	return id, err
}

// detachFromClosedSprint — переоткрытая задача выходит из закрытого спринта:
// его состав заморожен (sprint_tasks), а задача снова планируется.
func (s *Store) detachFromClosedSprint(tx *sql.Tx, id int64, author, why string) error {
	var name string
	err := tx.QueryRow(`SELECT sp.name FROM tasks t JOIN sprints sp ON sp.id = t.sprint WHERE t.id = ? AND sp.state = 'closed'`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tasks SET sprint = NULL WHERE id = ?`, id); err != nil {
		return err
	}
	text := "Спринт: вынута из закрытого спринта «" + name + "» (переоткрыта)"
	if why != "" {
		text += ": " + why
	}
	return s.logTx(tx, id, "event", author, text)
}

// SprintTasks — задачи спринта по рангу, вместе с закрытыми.
func (s *Store) SprintTasks(ctx context.Context, id int64) ([]*Task, error) {
	return s.List(ctx, Filter{Sprint: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}

// snapBurndown пересчитывает сегодняшнюю точку всех активных спринтов.
func (s *Store) snapBurndown(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT INTO sprint_burndown(sprint_id, day, scope, remaining)
		SELECT sp.id, ?,
			COALESCE(SUM(CASE WHEN st.category <> 'cancelled' THEN t.points END), 0),
			COALESCE(SUM(CASE WHEN st.category NOT IN ('done', 'cancelled') THEN t.points END), 0)
		FROM sprints sp LEFT JOIN tasks t ON t.sprint = sp.id LEFT JOIN task_state st ON st.task_id = t.id
		WHERE sp.state = 'active' GROUP BY sp.id
		ON CONFLICT(sprint_id, day) DO UPDATE SET scope = excluded.scope, remaining = excluded.remaining`, s.today())
	return err
}

// BurnDay — день спринта: объём и остаток (nil — день ещё не наступил) и идеальная линия.
type BurnDay struct {
	Day       string  `json:"day"`
	Scope     *int    `json:"scope,omitempty"`
	Remaining *int    `json:"remaining,omitempty"`
	Ideal     float64 `json:"ideal"`
}

// Burndown — точки по дням от начала до конца спринта. Дни без записи
// наследуют предыдущую (ничего не менялось).
func (s *Store) Burndown(ctx context.Context, id int64) ([]BurnDay, error) {
	sp, err := s.Sprint(ctx, id)
	if err != nil {
		return nil, err
	}
	if sp.StartDate == "" || sp.State == "planned" || !isAdmin(ctx) { // точки сняты по всей доске
		return []BurnDay{}, nil
	}
	end := sp.EndDate
	last := s.today()
	if sp.State == "closed" && sp.CompletedAt != "" {
		if t, err := time.Parse(timeLayout, sp.CompletedAt); err == nil {
			last = t.In(time.Local).Format(dateLayout)
		}
	}
	if end == "" || last > end {
		end = max(last, sp.StartDate)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT day, scope, remaining FROM sprint_burndown WHERE sprint_id = ? ORDER BY day`, id)
	if err != nil {
		return nil, err
	}
	type pt struct{ scope, rem int }
	rec := map[string]pt{}
	for rows.Next() {
		var d string
		var p pt
		if err := rows.Scan(&d, &p.scope, &p.rem); err != nil {
			rows.Close()
			return nil, err
		}
		rec[d] = p
	}
	rows.Close()
	start, _ := time.Parse(dateLayout, sp.StartDate)
	stop, _ := time.Parse(dateLayout, end)
	n := int(stop.Sub(start).Hours()/24) + 1
	if n > 400 {
		n = 400
	}
	committed := 0
	if sp.Committed != nil {
		committed = *sp.Committed
	}
	out := make([]BurnDay, 0, n)
	var cur *pt
	for i := 0; i < n; i++ {
		d := start.AddDate(0, 0, i).Format(dateLayout)
		bd := BurnDay{Day: d}
		if n > 1 {
			bd.Ideal = float64(committed) * float64(n-1-i) / float64(n-1)
		}
		if p, ok := rec[d]; ok {
			pp := p
			cur = &pp
		}
		if d <= last && cur != nil {
			sc, rm := cur.scope, cur.rem
			bd.Scope, bd.Remaining = &sc, &rm
		}
		out = append(out, bd)
	}
	return out, nil
}

// burndownSVG рисует burndown простым SVG: идеальная линия пунктиром,
// остаток — ступенькой, объём — тонкой линией сверху. Без JS.
func burndownSVG(days []BurnDay) template.HTML { return burndownSVGLang(defaultLng, days) }

func burndownSVGLang(lang string, days []BurnDay) template.HTML {
	if len(days) == 0 {
		return template.HTML(`<p class="muted small">` + esc(tr(lang, "burn.empty")) + `</p>`)
	}
	const w, h, l, r, t, b = 640.0, 220.0, 36.0, 10.0, 10.0, 28.0
	top := 1
	for _, d := range days {
		top = max(top, int(d.Ideal+0.5))
		if d.Scope != nil {
			top = max(top, *d.Scope)
		}
	}
	x := func(i int) float64 {
		if len(days) == 1 {
			return l
		}
		return l + float64(i)*(w-l-r)/float64(len(days)-1)
	}
	y := func(v float64) float64 { return t + (h-t-b)*(1-v/float64(top)) }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="burndown" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, esc(tr(lang, "burn.aria")))
	// Оси и сетка: 0, половина, верх.
	for _, v := range []int{0, top / 2, top} {
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="grid"/><text x="%.1f" y="%.1f" class="ax" text-anchor="end">%d</text>`,
			l, y(float64(v)), w-r, y(float64(v)), l-4, y(float64(v))+4, v)
	}
	step := max(1, len(days)/7)
	for i, d := range days {
		if i%step == 0 || i == len(days)-1 {
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" class="ax" text-anchor="middle">%s</text>`, x(i), h-8, d.Day[8:10]+"."+d.Day[5:7])
		}
	}
	fmt.Fprintf(&sb, `<polyline class="ideal" points="%.1f,%.1f %.1f,%.1f"/>`, x(0), y(days[0].Ideal), x(len(days)-1), y(0))
	var scope, rem []string
	for i, d := range days {
		if d.Remaining == nil {
			continue
		}
		if len(rem) > 0 && i > 0 { // ступенька: сперва по горизонтали до дня
			rem = append(rem, fmt.Sprintf("%.1f,%s", x(i), strings.Split(rem[len(rem)-1], ",")[1]))
			scope = append(scope, fmt.Sprintf("%.1f,%s", x(i), strings.Split(scope[len(scope)-1], ",")[1]))
		}
		rem = append(rem, fmt.Sprintf("%.1f,%.1f", x(i), y(float64(*d.Remaining))))
		scope = append(scope, fmt.Sprintf("%.1f,%.1f", x(i), y(float64(*d.Scope))))
	}
	if len(rem) > 0 {
		fmt.Fprintf(&sb, `<polyline class="scope" points="%s"/>`, strings.Join(scope, " "))
		fmt.Fprintf(&sb, `<polyline class="remaining" points="%s"/>`, strings.Join(rem, " "))
		last := days[0]
		for _, d := range days {
			if d.Remaining != nil {
				last = d
			}
		}
		fmt.Fprintf(&sb, `<title>%s</title>`, esc(tr(lang, "burn.title", *last.Remaining, *last.Scope)))
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}

// PlanInput — состав спринта одним пакетом.
type PlanInput struct {
	Add    []int64 `json:"-"`
	Remove []int64 `json:"-"`
	DryRun bool    `json:"dry_run"`
	Author string  `json:"author"`
	// IfUpdatedAt — updated_at, которые видел клиент, по номеру задачи.
	IfUpdatedAt map[string]string `json:"if_updated_at"`
	// Undo — это отмена прошлого действия: начатая задача выходит из спринта без
	// смены статуса. Принимается только вместе с if_updated_at на каждую задачу
	// из remove — сервер убеждается, что с момента добавления её не трогали.
	Undo bool `json:"undo"`
	AckWarnings bool `json:"ack_warnings"`
}

// SprintLoad — объём спринта: SP и число задач.
type SprintLoad struct {
	Points int `json:"points"`
	Tasks  int `json:"tasks"`
}

// PlanResult — итог: спринт до правки, объём после, velocity, затронутые задачи.
type PlanResult struct {
	Sprint   *Sprint       `json:"sprint"`
	Velocity float64       `json:"velocity"`
	After    SprintLoad    `json:"after"`
	DryRun   bool          `json:"dry_run,omitempty"`
	Count    int           `json:"count"`
	Tasks    []*Task       `json:"tasks"`
	Failures []BulkFailure `json:"failures"`
	Warnings []TaskWarnings `json:"warnings,omitempty"`
}

// Plan — добавить и вынуть задачи спринта одной транзакцией: всё или ничего.
// Пробный прогон откатывается.
func (s *Store) Plan(ctx context.Context, sprintID int64, in PlanInput) (*PlanResult, error) {
	if err := s.writeIDs(ctx, append(append([]int64{}, in.Add...), in.Remove...)...); err != nil {
		return nil, err
	}
	before, err := s.Sprint(ctx, sprintID)
	if err != nil {
		return nil, err
	}
	if before.State == "closed" {
		return nil, invalid("sprint %q is closed: its tasks are frozen", before.Name)
	}
	if len(in.Add)+len(in.Remove) == 0 {
		return nil, invalid("nothing to do: give add and/or remove")
	}
	isRemove := map[int64]bool{}
	for _, id := range in.Remove {
		isRemove[id] = true
	}
	for _, id := range in.Add {
		if isRemove[id] {
			return nil, invalid("task #%d is in both add and remove", id)
		}
	}
	ids := append(append([]int64{}, in.Add...), in.Remove...)
	ref := strconv.FormatInt(sprintID, 10)
	// if_updated_at: ключ — номер или ключ задачи (как в add/remove), только из
	// этого пакета; иначе проверка молча не сработала бы.
	ifUpdated := map[string]string{}
	inBatch := map[int64]bool{}
	for _, id := range ids {
		inBatch[id] = true
	}
	if in.Undo {
		for _, id := range in.Remove {
			covered := false
			for k := range in.IfUpdatedAt {
				if rid, err := resolveRef(s.db, k); err == nil && rid == id {
					covered = true
				}
			}
			if !covered {
				return nil, invalid("undo: for task #%d give if_updated_at — the answer of the action being undone", id)
			}
		}
	}
	for k, v := range in.IfUpdatedAt {
		id, err := resolveRef(s.db, k)
		if err != nil {
			return nil, invalid("if_updated_at[%q]: %v", k, err)
		}
		if !inBatch[id] {
			return nil, invalid("if_updated_at[%q]: task #%d is not in add or remove", k, id)
		}
		ifUpdated[strconv.FormatInt(id, 10)] = v
	}
	// Вынуть можно только то, что в этом спринте: иначе «убрать из спринта»
	// молча выбросило бы задачу из соседнего.
	check := func(tx *sql.Tx) error {
		var fails []BulkFailure
		for _, id := range in.Remove {
			var cur sql.NullInt64
			err := tx.QueryRow(`SELECT sprint FROM tasks WHERE id = ?`, id).Scan(&cur)
			if errors.Is(err, sql.ErrNoRows) {
				continue // «нет задачи» назовёт сам пакет
			}
			if err != nil {
				return err
			}
			if !cur.Valid || cur.Int64 != sprintID {
				fails = append(fails, BulkFailure{ID: id, Error: "is not in " + before.Name})
			}
		}
		if len(fails) > 0 {
			return &BulkError{Failures: fails}
		}
		return nil
	}
	res, err := s.bulk(ctx, ids, "", in.AckWarnings, check, func(cur *Task) Patch {
		p := Patch{Author: in.Author, IfUpdatedAt: ifUpdated[strconv.FormatInt(cur.ID, 10)]}
		to := ref
		if isRemove[cur.ID] {
			to = ""
		}
		p.Sprint = &to
		p.LeaveStarted = in.Undo && isRemove[cur.ID]
		return p
	}, in.DryRun)
	if err != nil {
		return nil, err
	}
	out := &PlanResult{Sprint: before, DryRun: in.DryRun, Count: res.Count, Tasks: res.Tasks, Failures: []BulkFailure{}, Warnings: res.Warnings,
		After: SprintLoad{Points: before.Points, Tasks: before.Tasks}}
	for _, d := range res.Sprints {
		if d.ID == sprintID {
			out.After = SprintLoad{Points: d.After, Tasks: d.TasksAfter}
			out.Velocity = d.Velocity
		}
	}
	if out.Velocity == 0 {
		out.Velocity, err = s.velocityAvg(s.db, 3)
	}
	return out, err
}
