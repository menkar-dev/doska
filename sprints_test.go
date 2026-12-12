package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func mkSprint(t *testing.T, s *Store, project, name string, capacity int) *Sprint {
	t.Helper()
	sp, err := s.CreateSprint(context.Background(), SprintInput{Name: &name, Capacity: &capacity, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return sp
}

func TestSprintLifecycleAndBurndown(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.now = func() time.Time { return day }
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	s1 := mkSprint(t, s, "infra", "Спринт 1", 10)
	s2 := mkSprint(t, s, "infra", "Спринт 2", 0)
	so := mkSprint(t, s, "other", "Чужой", 0)
	if _, err := s.CreateSprint(ctx, SprintInput{Name: ptr("Спринт 1"), Author: "test"}); err == nil {
		t.Fatal("дубль имени спринта")
	}

	in := func(n *NewTask) { n.Project = "infra"; n.Sprint = "Спринт 1" }
	a := mk(t, s, "a", in, func(n *NewTask) { n.Points = ptrInt(5) })
	b := mk(t, s, "b", in, func(n *NewTask) { n.Points = ptrInt(3) })
	c := mk(t, s, "c", func(n *NewTask) { n.Project = "infra"; n.Points = ptrInt(8) })
	if _, err := s.Update(ctx, c, Patch{Sprint: ptr(itoa(s1.ID)), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if !logHas(t, s, c, "Sprint: backlog → Спринт 1") {
		t.Fatal("добавление в спринт не в журнале")
	}
	if sp, _ := s.Sprint(ctx, s1.ID); sp.Points != 16 || !sp.Over() {
		t.Fatalf("ёмкость: %+v", sp)
	}
	// спринт общий — задача другого проекта в него тоже ложится.
	oth := mk(t, s, "чужая", func(n *NewTask) { n.Project = "other" })
	if _, err := s.Update(ctx, oth, Patch{Sprint: ptr(itoa(s1.ID)), Author: "test"}); err != nil {
		t.Fatalf("задача другого проекта в общий спринт: %v", err)
	}
	if _, err := s.Update(ctx, oth, Patch{Sprint: ptr(""), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, c, Patch{Sprint: ptr("active"), Author: "test"}); err == nil {
		t.Fatal("active без идущего спринта")
	}
	must(t, errOnly(s.Update(ctx, c, Patch{Sprint: ptr(""), Author: "test"})))

	// Старт: обязательство — SP на момент старта; второй идущий — конфликт.
	st, err := s.StartSprint(ctx, s1.ID, SprintInput{Goal: ptr("доставить X"), Author: "test"})
	if err != nil || st.State != "active" || *st.Committed != 8 || st.StartDate != "2026-12-01" || st.EndDate != "2026-12-15" || st.Goal != "доставить X" {
		t.Fatalf("старт: %v %+v", err, st)
	}
	if _, err := s.StartSprint(ctx, s2.ID, SprintInput{Author: "test"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("второй идущий: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE sprints SET state = 'active' WHERE id = ?`, s2.ID); err == nil {
		t.Fatal("индекс пропустил второй идущий спринт")
	}

	// Burndown по дням: 2-го закрыли 3 SP, 3-го добавили 8 SP, 4-го ничего.
	day = day.AddDate(0, 0, 1)
	setStatus(t, s, b, "done")
	day = day.AddDate(0, 0, 1)
	if _, err := s.Update(ctx, c, Patch{Sprint: ptr("active"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	day = day.AddDate(0, 0, 1)
	days, err := s.Burndown(ctx, s1.ID)
	if err != nil || len(days) != 15 {
		t.Fatalf("burndown: %v, дней %d", err, len(days))
	}
	want := []struct{ scope, rem int }{{8, 8}, {8, 5}, {16, 13}, {16, 13}}
	for i, w := range want {
		d := days[i]
		if d.Scope == nil || *d.Scope != w.scope || *d.Remaining != w.rem {
			t.Fatalf("день %d (%s): %+v, ждали %+v", i, d.Day, d, w)
		}
	}
	if days[4].Remaining != nil || days[0].Ideal != 8 || days[14].Ideal != 0 {
		t.Fatalf("будущее и идеальная линия: %+v %+v", days[4], days[14])
	}
	svg := string(burndownSVG(days))
	if !strings.Contains(svg, `class="remaining"`) || !strings.Contains(svg, `class="ideal"`) || !strings.Contains(svg, "Remaining 13 SP of 16") {
		t.Fatalf("SVG: %s", svg)
	}

	// Завершение: без выбора — отказ; new — новый спринт с хвостом.
	_, err = s.CompleteSprint(ctx, s1.ID, CompleteInput{Author: "test"})
	var ce *ConfirmError
	if !errors.As(err, &ce) || ce.Count != 2 || !strings.Contains(ce.Msg, "\"Спринт 2\"") {
		t.Fatalf("завершение без выбора: %v", err)
	}
	res, err := s.CompleteSprint(ctx, s1.ID, CompleteInput{MoveTo: "new", Author: "test"})
	if err != nil || len(res.Moved) != 2 || res.MovedTo != "Спринт 1 (continued)" || res.Sprint.State != "closed" {
		t.Fatalf("завершение: %v %+v", err, res)
	}
	for _, id := range []int64{a, c} {
		tk, _ := s.Get(ctx, id)
		if tk.SprintName != "Спринт 1 (continued)" || !logHas(t, s, id, "Sprint: Спринт 1 → Спринт 1 (continued) («Спринт 1» completed)") {
			t.Fatalf("хвост #%d: %+v", id, tk)
		}
	}
	if tk, _ := s.Get(ctx, b); tk.SprintName != "Спринт 1" || tk.SprintState != "closed" {
		t.Fatalf("сделанная ушла из закрытого спринта: %+v", tk)
	}
	// Закрытый — только история.
	if _, err := s.UpdateSprint(ctx, s1.ID, SprintInput{Goal: ptr("другая"), Author: "test"}); err == nil {
		t.Fatal("правка закрытого спринта")
	}
	if _, err := s.Update(ctx, a, Patch{Sprint: ptr(itoa(s1.ID)), Author: "test"}); err == nil {
		t.Fatal("задача в закрытый спринт")
	}
	if _, err := s.CompleteSprint(ctx, s1.ID, CompleteInput{MoveTo: "backlog", Author: "test"}); err == nil {
		t.Fatal("повторное завершение")
	}
	if closedDays, _ := s.Burndown(ctx, s1.ID); len(closedDays) != 15 || *closedDays[3].Remaining != 13 {
		t.Fatalf("burndown закрытого: %+v", closedDays)
	}

	// спринт общий — перенос задачи в другой проект оставляет её в спринте.
	moved, err := s.Update(ctx, a, Patch{Project: ptr("other"), Author: "test"})
	if err != nil || moved.SprintID == nil {
		t.Fatalf("перенос в другой проект вынул из общего спринта: %v %+v", err, moved)
	}
	// Удаление запланированного: задачи — в бэклог с подтверждением.
	cont, _ := s.sprintRef(ctx, "Спринт 1 (continued)")
	if err := s.DeleteSprint(ctx, cont, 0, "test"); !errors.As(err, &ce) || ce.Count != 2 {
		t.Fatalf("удаление без подтверждения: %v", err)
	}
	must(t, s.DeleteSprint(ctx, cont, 2, "test"))
	if tk, _ := s.Get(ctx, c); tk.SprintID != nil || !logHas(t, s, c, "(sprint deleted)") {
		t.Fatalf("удаление спринта: %+v", tk)
	}

	// Next без запланированных — отказ; архивный проект — только чтение.
	s3 := mkSprint(t, s, "other", "Чужой 2", 0)
	must(t, errOnly(s.Update(ctx, a, Patch{Sprint: ptr("Чужой 2"), Author: "test"})))
	if _, err := s.StartSprint(ctx, s3.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	must(t, s.DeleteSprint(ctx, so.ID, 0, "test"))
	must(t, s.DeleteSprint(ctx, s2.ID, 0, "test")) // планируемых больше нет: спринты общие
	if _, err := s.CompleteSprint(ctx, s3.ID, CompleteInput{MoveTo: "next", Author: "test"}); err == nil {
		t.Fatal("next без запланированных")
	}
	s4 := mkSprint(t, s, "other", "Чужой 3", 0)
	if _, err := s.CompleteSprint(ctx, s3.ID, CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArchiveProject(ctx, "other", true, "test"); err != nil {
		t.Fatal(err)
	}
	// Спринт общий: архив одного проекта его не замораживает.
	if _, err := s.UpdateSprint(ctx, s4.ID, SprintInput{Goal: ptr("x"), Author: "test"}); err != nil {
		t.Fatalf("правка общего спринта после архива проекта: %v", err)
	}
	if _, err := s.Update(ctx, a, Patch{Sprint: ptr("Чужой 3"), Author: "test"}); err == nil {
		t.Fatal("задачу архивного проекта добавили в спринт")
	}
}

// Закрытый спринт — история: со стороны задачи его не меняют.
func TestClosedSprintIsHistory(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	sp := mkSprint(t, s, "infra", "С1", 0)
	nx := mkSprint(t, s, "infra", "С2", 0)
	done := mk(t, s, "сделана", func(n *NewTask) { n.Project = "infra"; n.Sprint = "С1"; n.Points = ptrInt(3) })
	tail := mk(t, s, "хвост", func(n *NewTask) { n.Project = "infra"; n.Sprint = "С1" })
	must(t, errOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	setStatus(t, s, done, "done")
	must(t, errOnly(s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "next", Author: "test"})))
	if tk, _ := s.Get(ctx, tail); tk.SprintName != "С2" {
		t.Fatalf("хвост: %+v", tk)
	}
	for name, p := range map[string]Patch{
		"из закрытого в бэклог":    {Sprint: ptr("")},
		"из закрытого в следующий": {Sprint: ptr(itoa(nx.ID))},
		"в другой проект":          {Project: ptr("other")},
		"оценка в SP":              {Points: ptrInt(5)},
	} {
		p.Author = "test"
		if _, err := s.Update(ctx, done, p); err == nil || !strings.Contains(err.Error(), "closed sprint \"С1\"") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Остальное — можно: заголовок, комментарий, статус по переходам.
	if _, err := s.Update(ctx, done, Patch{Title: ptr("сделана (уточнено)"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if sp2, _ := s.Sprint(ctx, sp.ID); sp2.Points != 3 {
		t.Fatalf("SP закрытого спринта: %+v", sp2)
	}
}

// Имена-выборы зарезервированы; имя по умолчанию — первое свободное.
func TestReservedNamesAndDefaultSprintName(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for _, n := range []string{"backlog", "Next", "new", "none", "-", "active", "#5", "12"} {
		if _, err := s.CreateSprint(ctx, SprintInput{Name: ptr(n), Author: "test"}); err == nil {
			t.Errorf("спринт %q принят", n)
		}
		if _, err := s.CreateVersion(ctx, "infra", VersionInput{Name: ptr(n), Author: "test"}); err == nil {
			t.Errorf("версия %q принята", n)
		}
	}
	mkSprint(t, s, "infra", "Sprint 2", 0)
	a, err := s.CreateSprint(ctx, SprintInput{Author: "test"})
	if err != nil || a.Name != "Sprint 3" {
		t.Fatalf("имя по умолчанию: %v %+v", err, a)
	}
	b, err := s.CreateSprint(ctx, SprintInput{Author: "test"})
	if err != nil || b.Name != "Sprint 4" {
		t.Fatalf("второе имя по умолчанию: %v %+v", err, b)
	}
	// Неизвестный ?project — страница, а не ошибка шаблона.
	srv := newTestServer(t)
	call(t, srv, "GET", "/sprints?project=nope", nil, 200)
	for _, path := range []string{"/releases?project=nope"} {
		if page := string(call(t, srv, "GET", path, nil, 200)); !strings.Contains(page, `There is no project &#34;nope&#34;`) {
			t.Errorf("%s: нет сообщения о неизвестном проекте", path)
		}
	}
	call(t, srv, "GET", "/?project=nope&sprint=active", nil, 404)
}

func errOnly(_ any, err error) error { return err }

func TestSprintsOverRESTAndMCP(t *testing.T) {
	srv := newTestServer(t)
	var sp Sprint
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"goal": "цель", "capacity": 5, "author": "владелец"}, 201), &sp)
	if sp.Name != "Sprint 1" || sp.State != "planned" || *sp.Capacity != 5 {
		t.Fatalf("создание: %+v", sp)
	}
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "estimate": 3, "sprint": sp.ID, "author": "владелец"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "b", "project": "infra", "estimate": 2, "author": "владелец"}, 201)

	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "start_sprint", "arguments": map[string]any{
		"sprint": "Sprint 1", "end_date": "2099-01-01", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"state": "active"`) || !strings.Contains(txt, `"committed": 3`) {
		t.Fatalf("start_sprint: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
		"id": "INF-2", "sprint": "active", "author": "claude-test", "verbose": true}}))
	if isErr || !strings.Contains(txt, `"sprint": "Sprint 1"`) {
		t.Fatalf("update_task sprint=active: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_tasks", "arguments": map[string]any{"sprint": "active"}}))
	if isErr || !strings.Contains(txt, `"count": 2`) {
		t.Fatalf("list_tasks sprint=active: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_sprint", "arguments": map[string]any{"sprint": "active", "project": "infra"}}))
	if isErr || !strings.Contains(txt, `"remaining": 5`) || !strings.Contains(txt, `"key": "INF-1"`) {
		t.Fatalf("get_sprint: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_sprints", "arguments": map[string]any{"project": "infra"}}))
	if isErr || !strings.Contains(txt, `"points": 5`) {
		t.Fatalf("list_sprints: %s", txt)
	}

	// Интерфейс: страница спринтов с burndown и доска спринта с колонкой бэклога.
	page := string(call(t, srv, "GET", "/sprints?project=infra", nil, 200))
	for _, w := range []string{`<svg class="burndown"`, "Goal: цель", "Complete sprint", "New sprint", "committed 3 SP"} {
		if !strings.Contains(page, w) {
			t.Fatalf("страница спринтов: нет %q", w)
		}
	}
	page = string(call(t, srv, "GET", "/?project=infra&sprint=active", nil, 200))
	if !strings.Contains(page, "sprint-head") || !strings.Contains(page, `data-drop-status="ready"`) || !strings.Contains(page, ">INF-2<") {
		t.Fatal("доска спринта: нет шапки, колонки бэклога или задачи")
	}

	body := call(t, srv, "POST", "/api/sprints/"+itoa(sp.ID)+"/complete", map[string]any{"author": "владелец"}, 409)
	if !strings.Contains(string(body), `"count":2`) {
		t.Fatalf("завершение без выбора: %s", body)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "complete_sprint", "arguments": map[string]any{
		"sprint": itoa(sp.ID), "move_unfinished_to": "backlog", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"state": "closed"`) {
		t.Fatalf("complete_sprint: %s", txt)
	}
	var got struct {
		Sprint   Sprint
		Burndown []BurnDay
	}
	json.Unmarshal(call(t, srv, "GET", "/api/sprints/"+itoa(sp.ID), nil, 200), &got)
	if got.Sprint.State != "closed" || len(got.Burndown) == 0 {
		t.Fatalf("GET спринта: %+v", got)
	}
}

func TestBurndownSVGSinglePointDrawsMarker(t *testing.T) {
	one := 5
	days := []BurnDay{
		{Day: "2026-12-01", Ideal: 5, Remaining: &one, Scope: &one},
		{Day: "2026-12-02", Ideal: 0},
	}
	svg := string(burndownSVG(days))
	if !strings.Contains(svg, `class="remaining-dot"`) || !strings.Contains(svg, `class="ideal"`) {
		t.Fatalf("одна точка без маркера: %s", svg)
	}
	two := 4
	days[1].Remaining, days[1].Scope = &two, &one
	if strings.Contains(string(burndownSVG(days)), "remaining-dot") {
		t.Fatal("маркер нужен только при одной точке")
	}
	if !strings.Contains(string(burndownSVG(nil)), "muted") {
		t.Fatal("ноль точек — по-прежнему заглушка")
	}
}

// Общий бэклог не содержит задач открытых спринтов; вынутые и вернувшиеся из закрытого — снова в нём.
func TestBacklogFilterSkipsOpenSprintTasks(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	act := mkSprint(t, s, "infra", "Акт", 0)
	mkSprint(t, s, "infra", "План", 0)
	free := mk(t, s, "свободная", func(n *NewTask) { n.Project = "infra" })
	inAct := mk(t, s, "в активном", func(n *NewTask) { n.Project = "infra"; n.Sprint = "Акт"; n.Points = ptrInt(2) })
	inPlan := mk(t, s, "в плане", func(n *NewTask) { n.Project = "infra"; n.Sprint = "План" })
	tail := mk(t, s, "хвост", func(n *NewTask) { n.Project = "infra"; n.Sprint = "Акт" })
	// В процессе владельца статус «в спринте, не начато» — категории backlog; воспроизводим это напрямую.
	for _, id := range []int64{inAct, inPlan, tail} {
		mustExec(t, s.db, `UPDATE tasks SET status = 'todo' WHERE id = ?`, id)
	}
	if tk, _ := s.Get(ctx, inAct); tk.Category != "backlog" || tk.SprintName != "Акт" {
		t.Fatalf("предпосылка: %+v", tk)
	}
	ids := func() map[int64]bool {
		m := map[int64]bool{}
		for _, tk := range mustList(t, s, Filter{Backlog: true}) {
			m[tk.ID] = true
		}
		return m
	}
	if got := ids(); !got[free] || got[inAct] || got[inPlan] || got[tail] {
		t.Fatalf("бэклог: %v", got)
	}
	if _, err := s.Update(ctx, inAct, Patch{Sprint: ptr(""), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); !got[inAct] {
		t.Fatalf("вынутая из спринта не вернулась в бэклог: %v", got)
	}
	must(t, errOnly(s.StartSprint(ctx, act.ID, SprintInput{Author: "test"})))
	must(t, errOnly(s.CompleteSprint(ctx, act.ID, CompleteInput{MoveTo: "backlog", Author: "test"})))
	if got := ids(); !got[tail] || got[inPlan] {
		t.Fatalf("после закрытия спринта: %v", got)
	}
	// Задача с неснятой ссылкой на закрытый спринт (вернулась в бэклог, sprint не обнулён) — в бэклоге.
	stuck := mk(t, s, "осталась в закрытом", func(n *NewTask) { n.Project = "infra" })
	mustExec(t, s.db, `UPDATE tasks SET sprint = ?, status = 'todo' WHERE id = ?`, act.ID, stuck)
	if tk, _ := s.Get(ctx, stuck); tk.SprintState != "closed" {
		t.Fatalf("предпосылка: %+v", tk)
	}
	if got := ids(); !got[stuck] {
		t.Fatalf("задача закрытого спринта не в бэклоге: %v", got)
	}
}
