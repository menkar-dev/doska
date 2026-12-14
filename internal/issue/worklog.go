package issue

import (
	"errors"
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

// LogWorkInput — списание времени; JSON-форма входа — service.LogWorkInputDTO.
type LogWorkInput struct {
	Time      string  // «1h 30m»; или Hours
	Hours     float64 // часы числом
	Day       string  // YYYY-MM-DD, по умолчанию сегодня
	Comment   string
	Remaining *float64 // явный остаток после списания; nil — уменьшить на списанное
	Author    string
}

// Worklog — запись журнала работ: без JSON-тегов, наружу уходит service.WorklogDTO.
type Worklog struct {
	ID      int64
	TaskID  int64
	Author  string
	Minutes int
	Day     string
	Comment string
	// CreatedAt — метка времени записи.
	CreatedAt string
	// Delta — на сколько минут запись уменьшила остаток; nil — остатка не было.
	Delta *int
}

// MarshalJSON не даёт закодировать модель мимо DTO: забытое место падает, а не меняет ответ молча.
func (Worklog) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Worklog:not-encodable:use-service.WorklogDTO")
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

// CanDeleteWorklog — по токену (агент, скрипт) удаляются только записи с тем же автором и не владельца;
// администратор в интерфейсе удаляет любую.
func CanDeleteWorklog(w *Worklog, author string, anyAuthor bool) error {
	if !anyAuthor && NormAssignee(w.Author) == Owner {
		return i18n.Forbidden("err.forbidden.worklog_owner", w.ID)
	}
	if !anyAuthor && w.Author != author {
		return i18n.Forbidden("err.forbidden.worklog_other", w.ID, w.Author)
	}
	return nil
}
