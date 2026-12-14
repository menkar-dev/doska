package issue

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Учёт времени. Потрачено — сумма журнала; остаток хранится в минутах, если задан явно, иначе равен
// оценке минус потрачено (не ниже нуля). Запись помнит delta_min: удаление возвращает ровно её,
// без дрейфа округлений.

// EvWorkLogged — ключ записи о списанном времени: лента задачи прячет её, время видно вкладкой Time.
const EvWorkLogged = "ev.work_logged"

// LogWorkInput — списание времени.
type LogWorkInput struct {
	Time      string   `json:"time"`  // «1h 30m»; или Hours
	Hours     float64  `json:"hours"` // часы числом
	Day       string   `json:"day"`   // YYYY-MM-DD, по умолчанию сегодня
	Comment   string   `json:"comment"`
	Remaining *float64 `json:"remaining_hours"` // явный остаток после списания; nil — уменьшить на списанное
	Author    string   `json:"author"`
}

// Единицы — от длинных к коротким: иначе «мин» разобралось бы как «м» и «ин».
var reDurPart = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(часов|часа|час|ч|дн|д|мин|м|min|h|m|d)?`)

// ParseDuration — «1h 30m», «1ч30м», «90m», «1.5h», «1,5» (часы), «1d» (8 ч) → минуты.
func ParseDuration(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, i18n.Invalid("err.worklog.empty_time")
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
		return 0, i18n.Invalid("err.worklog.time_format", s)
	}
	if !(total < 24*60+1) {
		return 0, i18n.Invalid("err.worklog.time_max", s)
	}
	mins := int(math.Round(total))
	if mins < 1 {
		return 0, i18n.Invalid("err.worklog.time_min", s)
	}
	if mins > 24*60 {
		return 0, i18n.Invalid("err.worklog.time_max", s)
	}
	return mins, nil
}

// Dur — минуты, подписанные на языке читателя.
type Dur int

func (d Dur) Text(lang string) string {
	h, m := int(d)/60, int(d)%60
	switch {
	case h == 0:
		return i18n.Tr(lang, "ev.dur_m", m)
	case m == 0:
		return i18n.Tr(lang, "ev.dur_h", h)
	}
	return i18n.Tr(lang, "ev.dur_hm", h, m)
}

// RemainingMin — остаток задачи в минутах: явный или оценка минус потрачено.
func RemainingMin(explicit *int, hours *float64, spent int) *int {
	if explicit != nil {
		return explicit
	}
	if hours != nil {
		r := max(0, HoursToMin(*hours)-spent)
		return &r
	}
	return nil
}

// WorkTask — задача глазами учёта времени.
type WorkTask struct {
	Project  string
	Handle   string
	Archived bool
	// Remaining — остаток, явный или от оценки; Explicit — только явный.
	Remaining *int
	Explicit  *int
}

// WorkRow — запись журнала работ глазами правил удаления.
type WorkRow struct {
	ID      int64
	Task    int64
	Author  string
	Minutes int
	Day     string
	// Delta — на сколько минут запись уменьшила остаток; nil — остатка не было.
	Delta *int
}

// WorkRepo — порт сценариев учёта времени: права до единицы работы и сама единица.
type WorkRepo interface {
	Today() string
	// CheckWrite — запись в задачу; CheckWriteWorklog — то же для задачи записи журнала работ.
	CheckWrite(ctx context.Context, task int64) error
	CheckWriteWorklog(ctx context.Context, id int64) error
	Write(ctx context.Context, fn func(WorkTx) error) error
}

// WorkTx — чтения и записи сценариев учёта времени внутри единицы работы; решений в них нет.
type WorkTx interface {
	// Sink — запись журнала задачи о списанном и удалённом времени.
	Sink
	WorkTask(ctx context.Context, id int64) (WorkTask, error)
	InsertWorklog(ctx context.Context, task int64, author string, minutes int, day, comment string, delta *int) (int64, error)
	// SetRemaining пишет явный остаток (nil — снять) и сдвигает updated_at.
	SetRemaining(ctx context.Context, task int64, minutes *int) error
	Worklog(ctx context.Context, id int64) (w WorkRow, found bool, err error)
	DeleteWorklog(ctx context.Context, id int64) error
}

// LogWork списывает время на задачу и возвращает номер записи.
func LogWork(ctx context.Context, r WorkRepo, id int64, in LogWorkInput) (int64, error) {
	if err := r.CheckWrite(ctx, id); err != nil {
		return 0, err
	}
	author := AuthorOr(in.Author)
	var mins int
	var err error
	switch {
	case strings.TrimSpace(in.Time) != "" && in.Hours != 0:
		return 0, i18n.Invalid("err.worklog.one_of")
	case strings.TrimSpace(in.Time) != "":
		mins, err = ParseDuration(in.Time)
	default:
		if !(in.Hours > 0 && in.Hours <= 24) {
			return 0, i18n.Invalid("err.worklog.hours_range_entry", in.Hours)
		}
		if mins = HoursToMin(in.Hours); mins < 1 {
			return 0, i18n.Invalid("err.worklog.hours_min", in.Hours)
		}
	}
	if err != nil {
		return 0, err
	}
	day := strings.TrimSpace(in.Day)
	today := r.Today()
	if day == "" {
		day = today
	}
	if err := CheckDue(day); err != nil {
		return 0, i18n.Invalid("err.worklog.day", day)
	}
	if day > today {
		return 0, i18n.Invalid("err.worklog.day_future", day)
	}
	comment := strings.TrimSpace(in.Comment)
	if len(comment) > 4000 {
		return 0, i18n.Invalid("err.worklog.comment_long")
	}
	var want *int
	if in.Remaining != nil {
		if err := CheckHours(i18n.Key("err.w.remaining"), *in.Remaining); err != nil {
			return 0, err
		}
		m := HoursToMin(*in.Remaining)
		want = &m
	}
	var wid int64
	err = r.Write(ctx, func(tx WorkTx) error {
		t, err := tx.WorkTask(ctx, id)
		if err != nil {
			return err
		}
		if t.Archived {
			return i18n.Invalid("err.worklog.archived", t.Project, t.Handle)
		}
		before := t.Remaining // явный или от оценки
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
		if wid, err = tx.InsertWorklog(ctx, id, author, mins, day, comment, delta); err != nil {
			return err
		}
		if err := tx.SetRemaining(ctx, id, after); err != nil {
			return err
		}
		var forDay, left, note any = "", "", ""
		if day != today {
			forDay = Ev("ev.work_day", day)
		}
		if after != nil {
			left = Ev("ev.work_left", Dur(*after))
		}
		if comment != "" {
			note = Ev("ev.work_note", comment)
		}
		return tx.Emit(ctx, &EntryAppended{Task: id, Author: author, Event: Ev(EvWorkLogged, Dur(mins), forDay, left, note)})
	})
	return wid, err
}

// CanDeleteWorklog — по токену (агент, скрипт) удаляются только записи с тем же автором и не владельца;
// администратор в интерфейсе удаляет любую.
func CanDeleteWorklog(w WorkRow, author string, anyAuthor bool) error {
	if !anyAuthor && NormAssignee(w.Author) == Owner {
		return i18n.Forbidden("err.forbidden.worklog_owner", w.ID)
	}
	if !anyAuthor && w.Author != author {
		return i18n.Forbidden("err.forbidden.worklog_other", w.ID, w.Author)
	}
	return nil
}

// DeleteWorklog удаляет запись и возвращает в явный остаток ровно то, на что она его уменьшила.
func DeleteWorklog(ctx context.Context, r WorkRepo, wid int64, author string, anyAuthor bool) error {
	if err := r.CheckWriteWorklog(ctx, wid); err != nil {
		return err
	}
	author = AuthorOr(author)
	return r.Write(ctx, func(tx WorkTx) error {
		w, found, err := tx.Worklog(ctx, wid)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.worklog", wid)
		}
		if err := CanDeleteWorklog(w, author, anyAuthor); err != nil {
			return err
		}
		t, err := tx.WorkTask(ctx, w.Task)
		if err != nil {
			return err
		}
		if t.Archived {
			return i18n.Invalid("err.worklog.archived_read", t.Project, t.Handle)
		}
		after := t.Explicit
		if after != nil && w.Delta != nil {
			v := min(600000, max(0, *after+*w.Delta))
			after = &v
		}
		if err := tx.DeleteWorklog(ctx, wid); err != nil {
			return err
		}
		if err := tx.SetRemaining(ctx, w.Task, after); err != nil {
			return err
		}
		var left any = ""
		if after != nil {
			left = Ev("ev.work_left", Dur(*after))
		}
		return tx.Emit(ctx, &EntryAppended{Task: w.Task, Author: author, Event: Ev("ev.work_deleted", Dur(w.Minutes), w.Day, w.Author, left)})
	})
}
