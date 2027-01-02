package web

import (
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func TestKazakhDatesAndRelativeTimes(t *testing.T) {
	f := langFuncs(i18n.LangKK, i18n.FallbackNames(i18n.LangKK))
	ago := f["ago"].(func(string) string)
	for d, want := range map[time.Duration]string{
		time.Second:     "жаңа ғана",
		5 * time.Minute: "5 мин бұрын",
		3 * time.Hour:   "3 сағ бұрын",
		30 * time.Hour:  "кеше",
	} {
		if got := ago(time.Now().Add(-d).UTC().Format(store.TimeLayout)); got != want {
			t.Errorf("%s ago: %q, want %q", d, got, want)
		}
	}
	at := time.Date(2026, 3, 9, 14, 5, 0, 0, time.Local)
	if got := whenLang(i18n.LangKK, at); got != "09.03.2026 14:05" {
		t.Errorf("date and time: %q", got)
	}
	if got := shortLang(i18n.LangKK, at); got != "09.03" {
		t.Errorf("short date: %q", got)
	}
}
