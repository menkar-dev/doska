package issue

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Валидаторы без базы: одно и то же значение — отказ с ключом и текстом на en и ru.
func TestValidators(t *testing.T) {
	long := strings.Repeat("я", MaxTitle+1)
	big := strings.Repeat("x", MaxText+1)
	cases := []struct {
		name   string
		err    error
		key    string
		en, ru string
	}{
		{"title empty", CheckTitle(""), "err.task.empty_title", "", ""},
		{"title long", CheckTitle(long), "err.task.title_long", "201 characters", "201 символов"},
		{"title reserved", CheckTitle("a\ue000"), "err.task.title_reserved", "U+E000", "U+E000"},
		{"text big", CheckText(i18n.Key("err.w.refs"), big), "err.task.text_big", "65 KB", "65 КБ"},
		{"points", CheckPoints(4), "err.task.estimate", "estimate 4 SP", "оценка 4 SP"},
		{"date", CheckDue("2026-13-01"), "err.task.date", "YYYY-MM-DD", "YYYY-MM-DD"},
		{"span", CheckSpan("2026-02-01", "2026-01-01"), "err.task.start_after_due", "is later than", "позже срока"},
		{"hours", CheckHours(i18n.Key("err.w.estimate"), MaxHours+1), "err.worklog.hours_range", "10000", "10000"},
		{"hours nan", CheckHours(i18n.Key("err.w.estimate"), -1), "err.worklog.hours_range", "-1", "-1"},
		{"value 6", CheckValue(6), "err.task.value", "value 6", "ценность 6"},
		{"value -1", CheckValue(-1), "err.task.value", "value -1", "ценность -1"},
		{"priority", func() error { _, err := ParsePriority("urgent"); return err }(), "err.task.priority", "urgent", "urgent"},
	}
	for _, c := range cases {
		if c.err == nil {
			t.Errorf("%s: ждали отказ", c.name)
			continue
		}
		if got := i18n.ErrKey(c.err); got != c.key {
			t.Errorf("%s: ключ %q, ждали %q", c.name, got, c.key)
		}
		if got := i18n.ErrText("en", c.err); !strings.Contains(got, c.en) {
			t.Errorf("%s: en %q без %q", c.name, got, c.en)
		}
		if got := i18n.ErrText("ru", c.err); !strings.Contains(got, c.ru) {
			t.Errorf("%s: ru %q без %q", c.name, got, c.ru)
		}
	}
}

func TestValidatorsAccept(t *testing.T) {
	ok := []error{
		CheckTitle("Задача"), CheckText(i18n.Key("err.w.refs"), strings.Repeat("x", MaxText)),
		CheckPoints(13), CheckDue(""), CheckDue("2026-02-28"), CheckSpan("", "2026-01-01"), CheckSpan("2026-01-01", "2026-01-01"),
		CheckHours(i18n.Key("err.w.estimate"), 0), CheckHours(i18n.Key("err.w.estimate"), MaxHours),
		CheckValue(1), CheckValue(5),
	}
	for i, err := range ok {
		if err != nil {
			t.Errorf("%d: %v", i, err)
		}
	}
	for in, want := range map[string]int{"": 2, "P0": 0, "critical": 0, "высокий": 1, " 3 ": 3, "Low": 3} {
		if got, err := ParsePriority(in); err != nil || got != want {
			t.Errorf("ParsePriority(%q) = %d, %v; ждали %d", in, got, err, want)
		}
	}
}

func TestNormTags(t *testing.T) {
	got := NormTags([]string{"#Beta, alpha", " ", "ALPHA", "gamma"})
	if strings.Join(got, ",") != "alpha,beta,gamma" {
		t.Fatalf("%v", got)
	}
}
