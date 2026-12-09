package main

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Учёт времени. Потрачено — сумма журнала; остаток хранится в минутах, если задан
// явно, иначе равен оценке минус потрачено (не ниже нуля). Запись помнит delta_min:
// удаление возвращает ровно её, без дрейфа округлений.

// maxHours — потолок оценки и остатка: больше — опечатка, а бесконечность
// не пережила бы JSON.
const maxHours = 10000

func checkHours(what K, h float64) error {
	if !(h >= 0 && h <= maxHours) {
		return invalid("err.worklog.hours_range", what, h, maxHours)
	}
	return nil
}

// hoursToMin — часы в целые минуты.
func hoursToMin(h float64) int { return int(math.Round(h * 60)) }

func minToHours(m int) float64 { return round2(float64(m) / 60) }

// Worklog — запись журнала работ.
type Worklog struct {
	ID        int64   `json:"id"`
	TaskID    int64   `json:"task_id"`
	Author    string  `json:"author"`
	Minutes   int     `json:"minutes"`
	Hours     float64 `json:"hours"`
	Day       string  `json:"day"`
	Comment   string  `json:"comment,omitempty"`
	CreatedAt string  `json:"created_at"`
	// Delta — на сколько минут запись уменьшила остаток; nil — остатка не было.
	Delta *int `json:"-"`
}

// Единицы — от длинных к коротким: иначе «мин» разобралось бы как «м» и «ин».
var reDurPart = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(часов|часа|час|ч|дн|д|мин|м|min|h|m|d)?`)

// parseDuration — «1h 30m», «1ч30м», «90m», «1.5h», «1,5» (часы), «1d» (8 ч) → минуты.
func parseDuration(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, invalid("err.worklog.empty_time")
	}
	rest := s
	total := 0.0
	for _, m := range reDurPart.FindAllStringSubmatchIndex(s, -1) {
		num, _ := strconv.ParseFloat(strings.ReplaceAll(s[m[2]:m[3]], ",", "."), 64)
		unit := ""
		if m[4] >= 0 {
			unit = s[m[4]:m[5]]
		}
		switch unit {
		case "d", "д", "дн":
			total += num * 8 * 60
		case "m", "м", "мин", "min":
			total += num
		default: // часы, и число без единицы — тоже часы
			total += num * 60
		}
		rest = strings.Replace(rest, s[m[0]:m[1]], "", 1)
	}
	if strings.TrimSpace(rest) != "" {
		return 0, invalid("err.worklog.time_format", s)
	}
	if !(total < 24*60+1) {
		return 0, invalid("err.worklog.time_max", s)
	}
	mins := int(math.Round(total))
	if mins < 1 {
		return 0, invalid("err.worklog.time_min", s)
	}
	if mins > 24*60 {
		return 0, invalid("err.worklog.time_max", s)
	}
	return mins, nil
}

func fmtMinutes(mins int) string {
	h, m := mins/60, mins%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d мин", m)
	case m == 0:
		return fmt.Sprintf("%d ч", h)
	}
	return fmt.Sprintf("%d ч %d мин", h, m)
}

// Dur — минуты, подписанные на языке читателя.
type Dur int

func (d Dur) Text(lang string) string {
	h, m := int(d)/60, int(d)%60
	switch {
	case h == 0:
		return tr(lang, "ev.dur_m", m)
	case m == 0:
		return tr(lang, "ev.dur_h", h)
	}
	return tr(lang, "ev.dur_hm", h, m)
}

// evWorkLogged — ключ записи о списанном времени: лента задачи прячет её, время видно вкладкой Time.
const evWorkLogged = "ev.work_logged"

func fmtHours(h float64) string { return fmtMinutes(hoursToMin(h)) }

func round2(h float64) float64 { return math.Round(h*100) / 100 }

// TimePct — доля потраченного: от потрачено+осталось, а без остатка — от оценки.
func (t *Task) TimePct() int {
	total := 0
	switch {
	case t.RemainingMin != nil:
		total = t.SpentMin + *t.RemainingMin
	case t.Hours != nil:
		total = hoursToMin(*t.Hours)
	}
	if total <= 0 {
		return 0
	}
	return min(100, t.SpentMin*100/total)
}

// TimeOver — потрачено больше оценки.
func (t *Task) TimeOver() bool { return t.Hours != nil && t.SpentMin > hoursToMin(*t.Hours) }

// ExplicitRemaining — явно заданный остаток в часах (для формы правки).
func (t *Task) ExplicitRemaining() *float64 {
	if t.ExplicitMin == nil {
		return nil
	}
	h := minToHours(*t.ExplicitMin)
	return &h
}

// LogWorkInput — списание времени.
type LogWorkInput struct {
	Time      string   `json:"time"`  // «1h 30m»; или Hours
	Hours     float64  `json:"hours"` // часы числом
	Day       string   `json:"day"`   // YYYY-MM-DD, по умолчанию сегодня
	Comment   string   `json:"comment"`
	Remaining *float64 `json:"remaining_hours"` // явный остаток после списания; nil — уменьшить на списанное
	Author    string   `json:"author"`
}

// remainingMin — остаток задачи в минутах: явный или оценка минус потрачено.
func remainingMin(explicit *int, hours *float64, spent int) *int {
	if explicit != nil {
		return explicit
	}
	if hours != nil {
		r := max(0, hoursToMin(*hours)-spent)
		return &r
	}
	return nil
}

func (s *Store) LogWork(ctx context.Context, id int64, in LogWorkInput) (*Worklog, error) {
	if err := s.canWriteTask(ctx, id); err != nil {
		return nil, err
	}
	author := authorOr(in.Author)
	var mins int
	var err error
	switch {
	case strings.TrimSpace(in.Time) != "" && in.Hours != 0:
		return nil, invalid("err.worklog.one_of")
	case strings.TrimSpace(in.Time) != "":
		mins, err = parseDuration(in.Time)
	default:
		if !(in.Hours > 0 && in.Hours <= 24) {
			return nil, invalid("err.worklog.hours_range_entry", in.Hours)
		}
		if mins = hoursToMin(in.Hours); mins < 1 {
			return nil, invalid("err.worklog.hours_min", in.Hours)
		}
	}
	if err != nil {
		return nil, err
	}
	day := strings.TrimSpace(in.Day)
	if day == "" {
		day = s.today()
	}
	if err := checkDue(day); err != nil {
		return nil, invalid("err.worklog.day", day)
	}
	if day > s.today() {
		return nil, invalid("err.worklog.day_future", day)
	}
	comment := strings.TrimSpace(in.Comment)
	if len(comment) > 4000 {
		return nil, invalid("err.worklog.comment_long")
	}
	var want *int
	if in.Remaining != nil {
		if err := checkHours(Key("err.w.remaining"), *in.Remaining); err != nil {
			return nil, err
		}
		m := hoursToMin(*in.Remaining)
		want = &m
	}
	var wid int64
	err = s.write(ctx, func(tx *sql.Tx) error {
		t, err := getTx(tx, id)
		if err != nil {
			return err
		}
		if t.ProjectArchived {
			return invalid("err.worklog.archived", t.Project, t.Handle())
		}
		before := t.RemainingMin // явный или от оценки
		after := want
		if after == nil && before != nil {
			v := max(0, *before-mins)
			after = &v
		}
		var delta *int
		if before != nil && after != nil {
			d := *before - *after
			delta = &d
		}
		res, err := insertID(tx, `INSERT INTO worklogs(task_id, author, minutes, day, comment, created_at, delta_min) VALUES (?,?,?,?,?,?,?)`,
			id, author, mins, day, comment, s.stamp(), delta)
		if err != nil {
			return err
		}
		wid = res
		if _, err := tx.Exec(`UPDATE tasks SET remaining_min = ?, updated_at = ? WHERE id = ?`, after, s.stamp(), id); err != nil {
			return err
		}
		var forDay, left, note any = "", "", ""
		if day != s.today() {
			forDay = ev("ev.work_day", day)
		}
		if after != nil {
			left = ev("ev.work_left", Dur(*after))
		}
		if comment != "" {
			note = ev("ev.work_note", comment)
		}
		return s.logTx(tx, id, author, ev(evWorkLogged, Dur(mins), forDay, left, note))
	})
	if err != nil {
		return nil, err
	}
	return s.worklog(ctx, wid)
}

func (s *Store) worklog(ctx context.Context, id int64) (*Worklog, error) {
	ws, err := s.scanWorklogs(s.db, `id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(ws) == 0 {
		return nil, notFound("err.nf.worklog", id)
	}
	return ws[0], nil
}

func (s *Store) scanWorklogs(q querier, where string, args ...any) ([]*Worklog, error) {
	rows, err := q.Query(`SELECT id, task_id, author, minutes, day, comment, created_at, delta_min FROM worklogs WHERE `+where+` ORDER BY day DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Worklog{}
	for rows.Next() {
		var w Worklog
		var d sql.NullInt64
		if err := rows.Scan(&w.ID, &w.TaskID, &w.Author, &w.Minutes, &w.Day, &w.Comment, &w.CreatedAt, &d); err != nil {
			return nil, err
		}
		if d.Valid {
			v := int(d.Int64)
			w.Delta = &v
		}
		w.Hours = minToHours(w.Minutes)
		out = append(out, &w)
	}
	return out, rows.Err()
}

// Worklogs — журнал работ задачи, свежие сверху.
func (s *Store) Worklogs(ctx context.Context, id int64) ([]*Worklog, error) {
	if err := s.canSeeTask(ctx, id); err != nil {
		return nil, err
	}
	if _, err := getTx(s.db, id); err != nil {
		return nil, err
	}
	return s.scanWorklogs(s.db, `task_id = ?`, id)
}

// DeleteWorklog удаляет запись и возвращает в явный остаток ровно то, на что
// она его уменьшила. anyAuthor — владелец в интерфейсе, удаляет любую запись;
// иначе (по токену: агент, скрипт) — только записи с тем же автором.
func (s *Store) DeleteWorklog(ctx context.Context, wid int64, author string, anyAuthor bool) error {
	if err := s.writeVia(ctx, "worklogs", wid); err != nil {
		return err
	}
	author = authorOr(author)
	return s.write(ctx, func(tx *sql.Tx) error {
		ws, err := s.scanWorklogs(tx, `id = ?`, wid)
		if err != nil {
			return err
		}
		if len(ws) == 0 {
			return notFound("err.nf.worklog", wid)
		}
		w := ws[0]
		if !anyAuthor && normAssignee(w.Author) == owner {
			return forbidden("err.forbidden.worklog_owner", wid)
		}
		if !anyAuthor && w.Author != author {
			return forbidden("err.forbidden.worklog_other", wid, w.Author)
		}
		t, err := getTx(tx, w.TaskID)
		if err != nil {
			return err
		}
		if t.ProjectArchived {
			return invalid("err.worklog.archived_read", t.Project, t.Handle())
		}
		after := t.ExplicitMin
		if after != nil && w.Delta != nil {
			v := min(600000, max(0, *after+*w.Delta))
			after = &v
		}
		if _, err := tx.Exec(`DELETE FROM worklogs WHERE id = ?`, wid); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET remaining_min = ?, updated_at = ? WHERE id = ?`, after, s.stamp(), w.TaskID); err != nil {
			return err
		}
		var left any = ""
		if after != nil {
			left = ev("ev.work_left", Dur(*after))
		}
		return s.logTx(tx, w.TaskID, author, ev("ev.work_deleted", Dur(w.Minutes), w.Day, w.Author, left))
	})
}
