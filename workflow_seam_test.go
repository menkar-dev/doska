package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// DOSKA-140: шов начального статуса и статусов входа/выхода из спринта.

func seamFlow(trans []Transition, sts ...WStatus) *Workflow {
	return &Workflow{Statuses: sts, Transitions: trans}
}

func TestWorkflowSprintSeam(t *testing.T) {
	doska := doskaFlow()
	wf := &Workflow{Statuses: doska.Statuses, Transitions: doska.Transitions}

	if got := wf.InitialStatus(); got == nil || got.Key != "backlog" {
		t.Fatalf("InitialStatus = %v", got)
	}
	if got := wf.InitialStatuses(); len(got) != 1 || got[0].Key != "backlog" {
		t.Fatalf("InitialStatuses = %v", got)
	}
	// Вход: из backlog — в To Do; из начатой не пускает процесс.
	if got := wf.SprintEnterStatus("backlog"); got != "ready" {
		t.Errorf("enter from backlog = %q", got)
	}
	if got := wf.SprintEnterStatus("review"); got != "" {
		t.Errorf("enter from review = %q", got)
	}
	// Выход: из To Do, Blocked, Waiting — прямо; из начатой — подсказка To Do.
	for _, from := range []string{"ready", "blocked", "waiting_owner"} {
		if k, h := wf.SprintLeaveStatus(from); k != "backlog" || h != nil {
			t.Errorf("leave from %s = %q, %v", from, k, h)
		}
	}
	for _, from := range []string{"in_progress", "review"} {
		k, h := wf.SprintLeaveStatus(from)
		if k != "" || h == nil || h.Label != "To Do" {
			t.Errorf("leave from %s = %q, %v; want hint To Do", from, k, h)
		}
	}

	// Свободный процесс (без переходов): первый backlog и первая очередь.
	free := seamFlow(nil,
		WStatus{Key: "b", Category: "backlog"}, WStatus{Key: "q", Category: "active", Queue: true},
		WStatus{Key: "w", Category: "active"})
	if free.SprintEnterStatus("b") != "q" {
		t.Error("free: enter")
	}
	if k, _ := free.SprintLeaveStatus("w"); k != "b" {
		t.Errorf("free: leave = %q", k)
	}

	// Строгий: To Do достижим только из X.
	strict := seamFlow([]Transition{{"b", "x"}, {"x", "q"}, {"q", "b"}},
		WStatus{Key: "b", Category: "backlog"}, WStatus{Key: "x", Category: "active"},
		WStatus{Key: "q", Category: "active", Queue: true})
	if strict.SprintEnterStatus("b") != "" || strict.SprintEnterStatus("x") != "q" {
		t.Error("strict: enter")
	}

	// Без очереди: статус не меняется.
	noQ := seamFlow(nil, WStatus{Key: "b", Category: "backlog"}, WStatus{Key: "a", Category: "active"})
	if noQ.SprintEnterStatus("b") != "" {
		t.Error("no queue: enter")
	}

	// Без пути назад в бэклог: ни ключа, ни подсказки.
	noBack := seamFlow([]Transition{{"b", "a"}},
		WStatus{Key: "b", Category: "backlog"}, WStatus{Key: "a", Category: "active"})
	if k, h := noBack.SprintLeaveStatus("a"); k != "" || h != nil {
		t.Errorf("no way back = %q, %v", k, h)
	}

	// Без backlog-статуса нового не создать.
	if (&Workflow{Statuses: []WStatus{{Key: "a", Category: "active"}}}).InitialStatus() != nil {
		t.Error("InitialStatus without backlog")
	}
}

// Охрана шва: перебор статусов ради входа в спринт и начального статуса
// живёт только в workflow.go.
func TestNoSprintStatusLoopsOutsideWorkflow(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	if len(files) == 0 {
		t.Fatal("не найдено ни одного .go-файла: скан бесполезен")
	}
	for _, f := range files {
		if f == "workflow.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, bad := range []string{`st.Category == "active" && st.Queue`, `FirstOf("backlog")`} {
			if strings.Contains(src, bad) {
				t.Errorf("%s: %s — используйте методы Workflow", f, bad)
			}
		}
	}
}

// Порядок выбора — как в sprintMoveStatus до выноса (f5e5e84).
func TestWorkflowSprintSeamOrder(t *testing.T) {
	// hint: сначала из active, даже если waiting стоит в списке раньше.
	hintActive := seamFlow([]Transition{{"x", "a"}, {"w", "b"}, {"a", "b"}},
		WStatus{Key: "b", Category: "backlog"}, WStatus{Key: "w", Category: "waiting"},
		WStatus{Key: "x", Category: "active"}, WStatus{Key: "a", Category: "active"})
	if k, h := hintActive.SprintLeaveStatus("x"); k != "" || h == nil || h.Key != "a" {
		t.Errorf("hint active-first = %q, %v", k, h)
	}
	// hint только из waiting.
	hintWaiting := seamFlow([]Transition{{"x", "w"}, {"w", "b"}},
		WStatus{Key: "b", Category: "backlog"}, WStatus{Key: "x", Category: "active"},
		WStatus{Key: "w", Category: "waiting"})
	if k, h := hintWaiting.SprintLeaveStatus("x"); k != "" || h == nil || h.Key != "w" {
		t.Errorf("hint waiting = %q, %v", k, h)
	}
	// Два backlog — первый.
	twoBacklogs := seamFlow(nil,
		WStatus{Key: "b1", Category: "backlog"}, WStatus{Key: "b2", Category: "backlog"},
		WStatus{Key: "a", Category: "active"})
	if k, _ := twoBacklogs.SprintLeaveStatus("a"); k != "b1" {
		t.Errorf("two backlogs leave = %q", k)
	}
	if got := twoBacklogs.InitialStatus(); got == nil || got.Key != "b1" {
		t.Errorf("two backlogs initial = %v", got)
	}
	// Две очереди — первая, куда пускает процесс.
	sts := []WStatus{{Key: "b", Category: "backlog"},
		{Key: "q1", Category: "active", Queue: true}, {Key: "q2", Category: "active", Queue: true}}
	if got := seamFlow(nil, sts...).SprintEnterStatus("b"); got != "q1" {
		t.Errorf("two queues free = %q", got)
	}
	if got := seamFlow([]Transition{{"b", "q2"}}, sts...).SprintEnterStatus("b"); got != "q2" {
		t.Errorf("two queues strict = %q", got)
	}
}
