package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Учёт времени.
//
// Оценка в часах — tasks.hours (estimate_hours). Журнал работ — worklogs:
// кто, сколько минут, за какой день и что сделал. Потрачено — сумма журнала.
// Остаток — tasks.remaining, если его задали явно; иначе оценка минус
// потрачено (не меньше нуля). Списание уменьшает остаток на списанное (или
// ставит указанный), удаление записи — возвращает. Задачи архивного проекта
// только для чтения: списывать на них нельзя.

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
}

// Единицы — от длинных к коротким: иначе «мин» разобралось бы как «м» и «ин».
var (
	reDurPart = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(часов|часа|час|ч|дн|д|мин|м|min|h|m|d)?`)
)

// parseDuration — «1h 30m», «1ч30м», «90m», «1.5h», «1,5» (часы), «1d» (8 ч) → минуты.
func parseDuration(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, invalid("пустое время: например 1h 30m, 45m или 1.5")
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
		return 0, invalid("время %q: ожидается вроде 1h 30m, 45m, 1.5h, 2ч или 1d (8 ч)", s)
	}
	min := int(math.Round(total))
	if min <= 0 {
		return 0, invalid("время %q: больше нуля", s)
	}
	if min > 24*60 {
		return 0, invalid("время %q: одной записью не больше 24 ч — разбейте по дням", s)
	}
	return min, nil
}

func fmtMinutes(min int) string {
	h, m := min/60, min%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d мин", m)
	case m == 0:
		return fmt.Sprintf("%d ч", h)
	}
	return fmt.Sprintf("%d ч %d мин", h, m)
}

func fmtHours(h float64) string {
	return fmtMinutes(int(math.Round(h * 60)))
}

func round2(h float64) float64 { return math.Round(h*100) / 100 }

// TimePct — доля потраченного: от потрачено+осталось, а без остатка — от оценки.
func (t *Task) TimePct() int {
	total := 0.0
	switch {
	case t.RemainingHours != nil:
		total = t.Spent + *t.RemainingHours
	case t.Hours != nil:
		total = *t.Hours
	}
	if total <= 0 {
		return 0
	}
	return int(math.Min(100, t.Spent*100/total))
}

// TimeOver — потрачено больше оценки.
func (t *Task) TimeOver() bool { return t.Hours != nil && t.Spent > *t.Hours }

// LogWorkInput — списание времени.
type LogWorkInput struct {
	Time      string   `json:"time"`  // «1h 30m»; или Hours
	Hours     float64  `json:"hours"` // часы числом
	Day       string   `json:"day"`   // YYYY-MM-DD, по умолчанию сегодня
	Comment   string   `json:"comment"`
	Remaining *float64 `json:"remaining_hours"` // явный остаток после списания; nil — уменьшить на списанное
	Author    string   `json:"author"`
}

// effectiveRemaining — остаток задачи: явный или оценка минус потрачено.
func effectiveRemaining(t *Task) *float64 {
	if t.Remaining != nil {
		return t.Remaining
	}
	if t.Hours != nil {
		r := round2(math.Max(0, *t.Hours-t.Spent))
		return &r
	}
	return nil
}

func (s *Store) LogWork(ctx context.Context, id int64, in LogWorkInput) (*Worklog, error) {
	author := authorOr(in.Author)
	var min int
	var err error
	switch {
	case strings.TrimSpace(in.Time) != "" && in.Hours != 0:
		return nil, invalid("укажите что-то одно: time или hours")
	case strings.TrimSpace(in.Time) != "":
		min, err = parseDuration(in.Time)
	default:
		if in.Hours <= 0 || in.Hours > 24 {
			return nil, invalid("часы %v: больше нуля и не больше 24 одной записью", in.Hours)
		}
		min = int(math.Round(in.Hours * 60))
	}
	if err != nil {
		return nil, err
	}
	day := strings.TrimSpace(in.Day)
	if day == "" {
		day = s.today()
	}
	if err := checkDue(day); err != nil {
		return nil, invalid("день %q: ожидается YYYY-MM-DD", day)
	}
	if day > s.today() {
		return nil, invalid("день %s ещё не наступил", day)
	}
	comment := strings.TrimSpace(in.Comment)
	if len(comment) > 4000 {
		return nil, invalid("комментарий к списанию длиннее 4000 байт")
	}
	if in.Remaining != nil && *in.Remaining < 0 {
		return nil, invalid("остаток %v ч: не меньше нуля", *in.Remaining)
	}
	var wid int64
	err = s.write(ctx, func(tx *sql.Tx) error {
		t, err := getTx(tx, id)
		if err != nil {
			return err
		}
		if t.ProjectArchived {
			return invalid("проект %q в архиве: задача %s только для чтения, время на неё не списывают", t.Project, t.Handle())
		}
		before := effectiveRemaining(t)
		var after *float64
		switch {
		case in.Remaining != nil:
			v := round2(*in.Remaining)
			after = &v
		case before != nil:
			v := round2(math.Max(0, *before-float64(min)/60))
			after = &v
		}
		res, err := tx.Exec(`INSERT INTO worklogs(task_id, author, minutes, day, comment, created_at) VALUES (?,?,?,?,?,?)`,
			id, author, min, day, comment, s.stamp())
		if err != nil {
			return err
		}
		wid, _ = res.LastInsertId()
		if _, err := tx.Exec(`UPDATE tasks SET remaining = ?, updated_at = ? WHERE id = ?`, after, s.stamp(), id); err != nil {
			return err
		}
		msg := "Списано " + fmtMinutes(min)
		if day != s.today() {
			msg += " за " + day
		}
		if after != nil {
			msg += "; остаток " + fmtHours(*after)
		}
		if comment != "" {
			msg += ": " + comment
		}
		return s.logTx(tx, id, "event", author, msg)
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
		return nil, notFound("запись журнала работ #%d", id)
	}
	return ws[0], nil
}

func (s *Store) scanWorklogs(q querier, where string, args ...any) ([]*Worklog, error) {
	rows, err := q.Query(`SELECT id, task_id, author, minutes, day, comment, created_at FROM worklogs WHERE `+where+` ORDER BY day DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Worklog{}
	for rows.Next() {
		var w Worklog
		if err := rows.Scan(&w.ID, &w.TaskID, &w.Author, &w.Minutes, &w.Day, &w.Comment, &w.CreatedAt); err != nil {
			return nil, err
		}
		w.Hours = round2(float64(w.Minutes) / 60)
		out = append(out, &w)
	}
	return out, rows.Err()
}

// Worklogs — журнал работ задачи, свежие сверху.
func (s *Store) Worklogs(ctx context.Context, id int64) ([]*Worklog, error) {
	if _, err := getTx(s.db, id); err != nil {
		return nil, err
	}
	return s.scanWorklogs(s.db, `task_id = ?`, id)
}

// DeleteWorklog удаляет запись и возвращает её время в остаток (если остаток задан).
func (s *Store) DeleteWorklog(ctx context.Context, wid int64, author string) error {
	author = authorOr(author)
	return s.write(ctx, func(tx *sql.Tx) error {
		var w Worklog
		err := tx.QueryRow(`SELECT id, task_id, author, minutes, day FROM worklogs WHERE id = ?`, wid).Scan(&w.ID, &w.TaskID, &w.Author, &w.Minutes, &w.Day)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("запись журнала работ #%d", wid)
		}
		if err != nil {
			return err
		}
		t, err := getTx(tx, w.TaskID)
		if err != nil {
			return err
		}
		if t.ProjectArchived {
			return invalid("проект %q в архиве: журнал работ задачи %s только для чтения", t.Project, t.Handle())
		}
		var after *float64
		if t.Remaining != nil {
			v := round2(*t.Remaining + float64(w.Minutes)/60)
			after = &v
		}
		if _, err := tx.Exec(`DELETE FROM worklogs WHERE id = ?`, wid); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET remaining = ?, updated_at = ? WHERE id = ?`, after, s.stamp(), w.TaskID); err != nil {
			return err
		}
		msg := fmt.Sprintf("Удалена запись журнала работ: %s за %s (%s)", fmtMinutes(w.Minutes), w.Day, w.Author)
		if after != nil {
			msg += "; остаток " + fmtHours(*after)
		}
		return s.logTx(tx, w.TaskID, "event", author, msg)
	})
}
