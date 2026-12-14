package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Сценарии учёта времени: списание и удаление записи. Права на задачу проверяет сервис до них; запись, остаток
// задачи и событие журнала — одна единица работы.

// LogWork списывает время на задачу и возвращает номер записи; today — «сегодня» хранилища.
func LogWork(ctx context.Context, units WorklogUnits, id int64, in LogWorkInput, today string) (int64, error) {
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
	err = units.Write(ctx, func(u WorklogUnit) error {
		t, err := u.WorkTask(ctx, id)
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
		if wid, err = u.WorklogTx().InsertWorklog(ctx, id, author, mins, day, comment, delta); err != nil {
			return err
		}
		if err := u.SetRemaining(ctx, id, after); err != nil {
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
		return u.Emit(ctx, &EntryAppended{Task: id, Author: author, Event: Ev(EvWorkLogged, Dur(mins), forDay, left, note)})
	})
	return wid, err
}

// DeleteWorklog удаляет запись и возвращает в явный остаток ровно то, на что она его уменьшила.
func DeleteWorklog(ctx context.Context, units WorklogUnits, wid int64, author string, anyAuthor bool) error {
	author = AuthorOr(author)
	return units.Write(ctx, func(u WorklogUnit) error {
		tx := u.WorklogTx()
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
		t, err := u.WorkTask(ctx, w.TaskID)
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
		if err := u.SetRemaining(ctx, w.TaskID, after); err != nil {
			return err
		}
		var left any = ""
		if after != nil {
			left = Ev("ev.work_left", Dur(*after))
		}
		return u.Emit(ctx, &EntryAppended{Task: w.TaskID, Author: author, Event: Ev("ev.work_deleted", Dur(w.Minutes), w.Day, w.Author, left)})
	})
}
