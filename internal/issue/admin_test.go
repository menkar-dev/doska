package issue

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

type fakeProjects map[string]bool // ключ → в архиве

func (f fakeProjects) ProjectState(ctx context.Context, key string) (bool, bool, error) {
	arch, ok := f[key]
	return arch, ok, nil
}

func (f fakeProjects) OpenProjectKeys(ctx context.Context) ([]string, error) {
	return []string{"a", "b"}, nil
}

func TestCheckProjectWritable(t *testing.T) {
	f := fakeProjects{"live": false, "old": true}
	if err := CheckProjectWritable(context.Background(), f, ""); err == nil {
		t.Fatal("задача без проекта не бывает, а запись принята")
	}
	if err := CheckProjectWritable(context.Background(), f, "live"); err != nil {
		t.Fatalf("живой проект: %v", err)
	}
	for key, code := range map[string]string{"old": "err.project.archived", "none": "err.project.unknown"} {
		err := CheckProjectWritable(context.Background(), f, key)
		if !errors.Is(err, i18n.ErrInvalid) || i18n.ErrKey(err) != code {
			t.Fatalf("%s: %v, ждали %s", key, err, code)
		}
	}
}

func TestCheckVersionName(t *testing.T) {
	for name, want := range map[string]string{"": "err.version.empty_name", "12": "err.version.name_digits", "#7": "err.version.name_digits", "next": "err.version.name_reserved"} {
		if _, err := CheckVersionName(name); i18n.ErrKey(err) != want {
			t.Errorf("%q: %v, ждали %s", name, err, want)
		}
	}
	if got, err := CheckVersionName("  1.4  "); err != nil || got != "1.4" {
		t.Fatalf("1.4: %q %v", got, err)
	}
}

func TestNextVersion(t *testing.T) {
	open := []*Version{{ID: 2, ReleaseDate: "2026-12-05"}, {ID: 3, ReleaseDate: "2026-12-20"}, {ID: 4}}
	if got := NextVersion(open, &Version{ID: 1, ReleaseDate: "2026-12-10"}); got.ID != 3 {
		t.Fatalf("после 12-10 ждали 3, получили %d", got.ID)
	}
	if got := NextVersion(open, &Version{ID: 1, ReleaseDate: "2027-01-01"}); got.ID != 4 {
		t.Fatalf("позже всех: версия без даты, получили %d", got.ID)
	}
	if got := NextVersion(nil, &Version{ID: 1}); got != nil {
		t.Fatalf("других нет: %v", got)
	}
}

func TestValidateWorkflow(t *testing.T) {
	ok := func() WorkflowInput {
		return WorkflowInput{Name: "W", Statuses: []workflow.WStatus{
			{Key: "todo", Label: "Todo", Category: "backlog"}, {Key: "done", Label: "Done", Category: "done"}},
			Transitions: []workflow.Transition{{From: "todo", To: "done"}, {From: "todo", To: "done"}, {From: "done", To: "done"}}}
	}
	in := ok()
	if err := validateWorkflow(&in); err != nil || len(in.Transitions) != 1 {
		t.Fatalf("дубль и петля отбрасываются: %v %v", err, in.Transitions)
	}
	for name, mut := range map[string]func(*WorkflowInput){
		"err.wf.no_statuses":          func(w *WorkflowInput) { w.Statuses = nil },
		"err.wf.need_backlog":         func(w *WorkflowInput) { w.Statuses[0].Category = "active" },
		"err.wf.status_twice":         func(w *WorkflowInput) { w.Statuses[1].Key = "todo" },
		"err.wf.waits_owner":          func(w *WorkflowInput) { w.Statuses[1].WaitsOwner = true },
		"err.wf.transition_no_status": func(w *WorkflowInput) { w.Transitions[0].To = "zzz" },
	} {
		w := ok()
		mut(&w)
		if err := validateWorkflow(&w); i18n.ErrKey(err) != name {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNoMovesCheck(t *testing.T) {
	if err := NoMovesCheck([]Move{{From: "a", To: "a", FromCategory: "x", ToCategory: "x", Count: 3}}); err != nil {
		t.Fatalf("тот же статус и категория — переезда нет: %v", err)
	}
	if err := NoMovesCheck([]Move{{From: "a", To: "a", FromCategory: "x", ToCategory: "y", Count: 3}}); i18n.ErrKey(err) != "err.mcp.workflow_apply" {
		t.Fatalf("смена категории — переезд: %v", err)
	}
}

func TestFilterWritable(t *testing.T) {
	own := &SavedFilter{Name: "f", Author: "claude-a"}
	if err := FilterWritable(own, "claude-a", false); err != nil {
		t.Fatalf("свой: %v", err)
	}
	if err := FilterWritable(own, "claude-b", false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("чужой: %v", err)
	}
	if err := FilterWritable(&SavedFilter{Name: "f", Author: Owner()}, "claude-a", false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("владельца по токену: %v", err)
	}
	if err := FilterWritable(own, "claude-b", true); err != nil {
		t.Fatalf("любой автор из интерфейса: %v", err)
	}
}
