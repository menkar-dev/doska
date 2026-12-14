// Package issue — правила полей задачи и сценарий создания. Не знает ни SQL, ни store: работает
// через Repo, поэтому его зовут и сервис, и тесты самого хранилища.
package issue

import (
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// PointScale — допустимые оценки в story points: ряд Фибоначчи, как на покер-планировании.
var PointScale = []int{1, 2, 3, 5, 8, 13}

const (
	DateLayout = "2006-01-02"
	// TimeLayout — метка времени записи в UTC.
	TimeLayout = "2006-01-02T15:04:05.000Z"

	// Пределы длины: заголовок — в символах, тексты — в байтах. Те же числа стоят в CHECK
	// таблицы tasks, так что обойти их мимо кода нельзя.
	MaxTitle = 200
	MaxText  = 64 << 10

	// MaxHours — потолок оценки и остатка: больше — опечатка, а бесконечность не пережила бы JSON.
	MaxHours = 10000
)

// ParsePriority принимает P0–P3, 0–3 и старые low/normal/high/critical.
func ParsePriority(v string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "p0", "0", "critical", "критично", "критичный":
		return 0, nil
	case "p1", "1", "high", "высокий":
		return 1, nil
	case "p2", "2", "normal", "", "обычный":
		return 2, nil
	case "p3", "3", "low", "низкий":
		return 3, nil
	}
	return 0, i18n.Invalid("err.task.priority", v)
}

func NormTags(tags []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tags {
		for _, p := range strings.Split(t, ",") {
			p = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(p), "#")))
			if p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

func CheckTitle(t string) error {
	if t == "" {
		return i18n.Invalid("err.task.empty_title")
	}
	if n := utf8.RuneCountInString(t); n > MaxTitle {
		return i18n.Invalid("err.task.title_long", n, MaxTitle)
	}
	if strings.ContainsRune(t, '\ue000') {
		return i18n.Invalid("err.task.title_reserved")
	}
	return nil
}

func CheckText(field i18n.K, v string) error {
	if len(v) > MaxText {
		return i18n.Invalid("err.task.text_big", field, (len(v)+1023)/1024, MaxText>>10)
	}
	return nil
}

func CheckPoints(p int) error {
	for _, v := range PointScale {
		if p == v {
			return nil
		}
	}
	return i18n.Invalid("err.task.estimate", p)
}

func CheckDue(d string) error { return CheckDate(i18n.Key("err.w.due"), d) }

func CheckDate(what i18n.K, d string) error {
	if d == "" {
		return nil
	}
	if _, err := time.Parse(DateLayout, d); err != nil {
		return i18n.Invalid("err.task.date", what, d)
	}
	return nil
}

// CheckSpan — начало не позже срока.
func CheckSpan(start, due string) error {
	if start != "" && due != "" && start > due {
		return i18n.Invalid("err.task.start_after_due", start, due)
	}
	return nil
}

func CheckHours(what i18n.K, h float64) error {
	if !(h >= 0 && h <= MaxHours) {
		return i18n.Invalid("err.worklog.hours_range", what, h, MaxHours)
	}
	return nil
}

// CheckValue — ценность 1–5.
func CheckValue(v int) error {
	if v < 1 || v > 5 {
		return i18n.Invalid("err.task.value", v)
	}
	return nil
}
