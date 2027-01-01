package web

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func keyOf(t *testing.T, w *store.HistWorld, id int64) string {
	t.Helper()
	x, err := w.S.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return x.Key
}

func TestSprintPathOnIssue(t *testing.T) {
	w := store.HistSetup(t)
	srv := histServer(t, w)
	id := store.Itoa(w.C)

	for lang, want := range map[string][]string{"en": {"Sprints", "carried over", "planned"}, "ru": {"Спринты", "перенесена", "запланирован"}} {
		body, _ := histGet(t, srv, "/browse/"+keyOf(t, w, w.C), lang, 200)
		_, row, ok := strings.Cut(body, `data-field="sprints"`)
		if !ok {
			t.Fatalf("%s: нет блока спринтов", lang)
		}
		row, _, _ = strings.Cut(row, `data-field="fix_version"`)
		for _, s := range append(want, `href="/sprints/`+store.Itoa(w.Sp.ID)+`">Спринт 1</a>`, "Спринт 1 (continued)") {
			if !strings.Contains(row, s) {
				t.Errorf("%s: в блоке нет %q", lang, s)
			}
		}
	}
	// A done issue never left its sprint, so the Sprint field is enough.
	page, _ := histGet(t, srv, "/browse/"+keyOf(t, w, w.A), "en", 200)
	if strings.Contains(page, `data-field="sprints"`) {
		t.Error("лишний блок у задачи одного спринта")
	}
	if !strings.Contains(page, `href="/sprints/`+store.Itoa(w.Sp.ID)+`"`) {
		t.Error("закрытый спринт в карточке задачи не ссылка")
	}

	body, _ := histGet(t, srv, "/api/v1/issues/"+id, "", 200)
	if !strings.Contains(body, `"outcome":"carried_over"`) || !strings.Contains(body, `"sprint":"Спринт 1 (continued)"`) {
		t.Errorf("REST: %.600s", body)
	}
	if body, _ = histGet(t, srv, "/api/v1/issues?project=infra", "", 200); strings.Contains(body, `"sprints"`) {
		t.Error("список задач несёт sprints")
	}
	get := func(args map[string]any) string {
		args["id"] = w.C
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_task", "arguments": args}))
		if isErr {
			t.Fatalf("get_task %v: %s", args, txt)
		}
		return txt
	}
	for _, args := range []map[string]any{{}, {"fields": []string{"sprints"}}} {
		if txt := get(args); !strings.Contains(txt, "carried_over") {
			t.Errorf("get_task %v: нет sprints: %s", args, txt)
		}
	}
	for _, v := range []string{"brief", "dev", "review", "qa"} {
		if txt := get(map[string]any{"view": v}); strings.Contains(txt, `"sprints"`) {
			t.Errorf("view=%s несёт sprints", v)
		}
	}
}

func TestReportsShowCarriedOver(t *testing.T) {
	w := store.HistSetup(t)
	srv := histServer(t, w)
	id := store.Itoa(w.Sp.ID)
	for lang, want := range map[string]string{"en": "carried over: 8 SP, issues: 1", "ru": "перенесено: 8 SP, задач: 1"} {
		body, _ := histGet(t, srv, "/reports?sprint="+id, lang, 200)
		for _, s := range []string{want, `<rect class="carried"`} {
			if !strings.Contains(body, s) {
				t.Errorf("%s: на странице отчётов нет %q", lang, s)
			}
		}
	}
	if body, _ := histGet(t, srv, "/api/v1/reports/burndown?sprint="+id, "", 200); !strings.Contains(body, `"carried_over":{"tasks":1,"points":8,"keys":["`) {
		t.Errorf("burndown: %.400s", body)
	}
	if body, _ := histGet(t, srv, "/api/v1/reports/velocity", "", 200); !strings.Contains(body, `"carried_over":8,"carried_over_tasks":1`) {
		t.Errorf("velocity: %s", body)
	}
}
