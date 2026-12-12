package workflow

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Отказ перехода: имя процесса, «из», «в» стоят на своих местах на обоих языках, код — ключ.
func TestTransitionErrTextAndCode(t *testing.T) {
	w := &Workflow{Name: "Строгий3", Statuses: []WStatus{
		{Key: "backlog", Label: "Backlog"}, {Key: "in_progress", Label: "In Progress"},
	}, Transitions: []Transition{{From: "in_progress", To: "backlog"}}}
	err := w.TransitionErr("backlog", "in_progress")
	if got, want := i18n.ErrText(i18n.LangEN, err), `invalid request: workflow "Строгий3" does not allow the transition "Backlog" → "In Progress"; from "Backlog" allowed: `; !strings.HasPrefix(got, want) {
		t.Errorf("en: %q", got)
	}
	if got, want := i18n.ErrText(i18n.LangRU, err), `неверный запрос: процесс «Строгий3» не разрешает переход «Backlog» → «In Progress»; из «Backlog» разрешено: `; !strings.HasPrefix(got, want) {
		t.Errorf("ru: %q", got)
	}
	if i18n.ErrKey(err) != "err.wf.transition" {
		t.Errorf("code = %q", i18n.ErrKey(err))
	}
}
