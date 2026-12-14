package store

import (
	"context"
	"database/sql"
	"math"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Учёт времени: чтения журнала работ и доли потраченного; списание, удаление записи и разбор
// длительности — в internal/issue, записи строк — в social_repo.go.

const maxHours = issue.MaxHours

// HoursToMin — часы в целые минуты.
func HoursToMin(h float64) int { return issue.HoursToMin(h) }

func minToHours(m int) float64 { return issue.MinToHours(m) }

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

// evWorkLogged — ключ записи о списанном времени: лента задачи прячет её, время видно вкладкой Time.
const evWorkLogged = issue.EvWorkLogged

func round2(h float64) float64 { return math.Round(h*100) / 100 }

// TimePct — доля потраченного: от потрачено+осталось, а без остатка — от оценки.
func (t *Task) TimePct() int {
	total := 0
	switch {
	case t.RemainingMin != nil:
		total = t.SpentMin + *t.RemainingMin
	case t.Hours != nil:
		total = HoursToMin(*t.Hours)
	}
	if total <= 0 {
		return 0
	}
	return min(100, t.SpentMin*100/total)
}

// TimeOver — потрачено больше оценки.
func (t *Task) TimeOver() bool { return t.Hours != nil && t.SpentMin > HoursToMin(*t.Hours) }

// ExplicitRemaining — явно заданный остаток в часах (для формы правки).
func (t *Task) ExplicitRemaining() *float64 {
	if t.ExplicitMin == nil {
		return nil
	}
	h := minToHours(*t.ExplicitMin)
	return &h
}

// LogWorkInput — списание времени.
type LogWorkInput = issue.LogWorkInput

// Worklog — запись журнала работ.
func (s *Store) Worklog(ctx context.Context, id int64) (*Worklog, error) {
	if err := s.seeVia(ctx, "worklogs", id); err != nil {
		return nil, err
	}
	ws, err := s.scanWorklogs(ctx, s.DB, `id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(ws) == 0 {
		return nil, i18n.NotFound("err.nf.worklog", id)
	}
	return ws[0], nil
}

func (s *Store) scanWorklogs(ctx context.Context, q Querier, where string, args ...any) ([]*Worklog, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, task_id, author, minutes, day, comment, created_at, delta_min FROM worklogs WHERE `+where+` ORDER BY day DESC, id DESC`, args...)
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
	if err := s.CanSeeTask(ctx, id); err != nil {
		return nil, err
	}
	if _, err := getTx(ctx, s.DB, id); err != nil {
		return nil, err
	}
	return s.scanWorklogs(ctx, s.DB, `task_id = ?`, id)
}
