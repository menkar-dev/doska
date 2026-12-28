package issue

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Остаток в минутах: явный, иначе оценка минус потрачено (не ниже нуля). Запись помнит delta_min: удаление возвращает ровно её, без дрейфа округлений.

// Лента задачи прячет эту запись: время видно на вкладке Time.
const EvWorkLogged = "ev.work_logged"

type LogWorkInput struct {
	Time      string
	Hours     float64
	Day       string
	Comment   string
	Remaining *float64 // nil — уменьшить на списанное
	Author    string
}

type Worklog struct {
	ID        int64
	TaskID    int64
	Author    string
	Minutes   int
	Day       string
	Comment   string
	CreatedAt string
	// nil — остатка не было
	Delta *int
}

// Забытое кодирование мимо DTO падает, а не меняет ответ молча.
func (Worklog) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Worklog:not-encodable:use-service.WorklogDTO")
}

// От длинных к коротким: иначе «мин» разобралось бы как «м» и «ин».
var reDurPart = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(часов|часа|час|ч|дн|д|мин|м|min|h|m|d)?`)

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
		default:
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

// По токену — только записи того же автора и не владельца.
func CanDeleteWorklog(w *Worklog, author string, anyAuthor bool) error {
	if !anyAuthor && NormAssignee(w.Author) == Owner() {
		return i18n.Forbidden("err.forbidden.worklog_owner", w.ID)
	}
	if !anyAuthor && w.Author != author {
		return i18n.Forbidden("err.forbidden.worklog_other", w.ID, w.Author)
	}
	return nil
}
