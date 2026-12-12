package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

func TestSprintLifecycleAndBurndown(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return day }
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	s1 := MkSprint(t, s, "infra", "Спринт 1", 10)
	s2 := MkSprint(t, s, "infra", "Спринт 2", 0)
	so := MkSprint(t, s, "other", "Чужой", 0)
	if _, err := s.CreateSprint(ctx, SprintInput{Name: Ptr("Спринт 1"), Author: "test"}); err == nil {
		t.Fatal("дубль имени спринта")
	}

	in := func(n *NewTask) { n.Project = "infra"; n.Sprint = "Спринт 1" }
	a := Mk(t, s, "a", in, func(n *NewTask) { n.Points = PtrInt(5) })
	b := Mk(t, s, "b", in, func(n *NewTask) { n.Points = PtrInt(3) })
	c := Mk(t, s, "c", func(n *NewTask) { n.Project = "infra"; n.Points = PtrInt(8) })
	if _, err := s.Update(ctx, c, Patch{Sprint: Ptr(Itoa(s1.ID)), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if !LogHas(t, s, c, "Sprint: backlog → Спринт 1") {
		t.Fatal("добавление в спринт не в журнале")
	}
	if sp, _ := s.Sprint(ctx, s1.ID); sp.Points != 16 || !sp.Over() {
		t.Fatalf("ёмкость: %+v", sp)
	}
	// спринт общий — задача другого проекта в него тоже ложится.
	oth := Mk(t, s, "чужая", func(n *NewTask) { n.Project = "other" })
	if _, err := s.Update(ctx, oth, Patch{Sprint: Ptr(Itoa(s1.ID)), Author: "test"}); err != nil {
		t.Fatalf("задача другого проекта в общий спринт: %v", err)
	}
	if _, err := s.Update(ctx, oth, Patch{Sprint: Ptr(""), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, c, Patch{Sprint: Ptr("active"), Author: "test"}); err == nil {
		t.Fatal("active без идущего спринта")
	}
	Must(t, ErrOnly(s.Update(ctx, c, Patch{Sprint: Ptr(""), Author: "test"})))

	// Старт: обязательство — SP на момент старта; второй идущий — конфликт.
	st, err := s.StartSprint(ctx, s1.ID, SprintInput{Goal: Ptr("доставить X"), Author: "test"})
	if err != nil || st.State != "active" || *st.Committed != 8 || st.StartDate != "2026-12-01" || st.EndDate != "2026-12-15" || st.Goal != "доставить X" {
		t.Fatalf("старт: %v %+v", err, st)
	}
	if _, err := s.StartSprint(ctx, s2.ID, SprintInput{Author: "test"}); !errors.Is(err, i18n.ErrConflict) {
		t.Fatalf("второй идущий: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE sprints SET state = 'active' WHERE id = ?`, s2.ID); err == nil {
		t.Fatal("индекс пропустил второй идущий спринт")
	}

	// Burndown по дням: 2-го закрыли 3 SP, 3-го добавили 8 SP, 4-го ничего.
	day = day.AddDate(0, 0, 1)
	SetStatus(t, s, b, "done")
	day = day.AddDate(0, 0, 1)
	if _, err := s.Update(ctx, c, Patch{Sprint: Ptr("active"), Author: "test"}); err != nil {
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
		if tk.SprintName != "Спринт 1 (continued)" || !LogHas(t, s, id, "Sprint: Спринт 1 → Спринт 1 (continued) («Спринт 1» completed)") {
			t.Fatalf("хвост #%d: %+v", id, tk)
		}
	}
	if tk, _ := s.Get(ctx, b); tk.SprintName != "Спринт 1" || tk.SprintState != "closed" {
		t.Fatalf("сделанная ушла из закрытого спринта: %+v", tk)
	}
	// Закрытый — только история.
	if _, err := s.UpdateSprint(ctx, s1.ID, SprintInput{Goal: Ptr("другая"), Author: "test"}); err == nil {
		t.Fatal("правка закрытого спринта")
	}
	if _, err := s.Update(ctx, a, Patch{Sprint: Ptr(Itoa(s1.ID)), Author: "test"}); err == nil {
		t.Fatal("задача в закрытый спринт")
	}
	if _, err := s.CompleteSprint(ctx, s1.ID, CompleteInput{MoveTo: "backlog", Author: "test"}); err == nil {
		t.Fatal("повторное завершение")
	}
	if closedDays, _ := s.Burndown(ctx, s1.ID); len(closedDays) != 15 || *closedDays[3].Remaining != 13 {
		t.Fatalf("burndown закрытого: %+v", closedDays)
	}

	// спринт общий — перенос задачи в другой проект оставляет её в спринте.
	moved, err := s.Update(ctx, a, Patch{Project: Ptr("other"), Author: "test"})
	if err != nil || moved.SprintID == nil {
		t.Fatalf("перенос в другой проект вынул из общего спринта: %v %+v", err, moved)
	}
	// Удаление запланированного: задачи — в бэклог с подтверждением.
	cont, _ := s.SprintRef(ctx, "Спринт 1 (continued)")
	if err := s.DeleteSprint(ctx, cont, 0, "test"); !errors.As(err, &ce) || ce.Count != 2 {
		t.Fatalf("удаление без подтверждения: %v", err)
	}
	Must(t, s.DeleteSprint(ctx, cont, 2, "test"))
	if tk, _ := s.Get(ctx, c); tk.SprintID != nil || !LogHas(t, s, c, "(sprint deleted)") {
		t.Fatalf("удаление спринта: %+v", tk)
	}

	// Next без запланированных — отказ; архивный проект — только чтение.
	s3 := MkSprint(t, s, "other", "Чужой 2", 0)
	Must(t, ErrOnly(s.Update(ctx, a, Patch{Sprint: Ptr("Чужой 2"), Author: "test"})))
	if _, err := s.StartSprint(ctx, s3.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	Must(t, s.DeleteSprint(ctx, so.ID, 0, "test"))
	Must(t, s.DeleteSprint(ctx, s2.ID, 0, "test")) // планируемых больше нет: спринты общие
	if _, err := s.CompleteSprint(ctx, s3.ID, CompleteInput{MoveTo: "next", Author: "test"}); err == nil {
		t.Fatal("next без запланированных")
	}
	s4 := MkSprint(t, s, "other", "Чужой 3", 0)
	if _, err := s.CompleteSprint(ctx, s3.ID, CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArchiveProject(ctx, "other", true, "test"); err != nil {
		t.Fatal(err)
	}
	// Спринт общий: архив одного проекта его не замораживает.
	if _, err := s.UpdateSprint(ctx, s4.ID, SprintInput{Goal: Ptr("x"), Author: "test"}); err != nil {
		t.Fatalf("правка общего спринта после архива проекта: %v", err)
	}
	if _, err := s.Update(ctx, a, Patch{Sprint: Ptr("Чужой 3"), Author: "test"}); err == nil {
		t.Fatal("задачу архивного проекта добавили в спринт")
	}
}

// Закрытый спринт — история: со стороны задачи его не меняют.
func TestClosedSprintIsHistory(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	sp := MkSprint(t, s, "infra", "С1", 0)
	nx := MkSprint(t, s, "infra", "С2", 0)
	done := Mk(t, s, "сделана", func(n *NewTask) { n.Project = "infra"; n.Sprint = "С1"; n.Points = PtrInt(3) })
	tail := Mk(t, s, "хвост", func(n *NewTask) { n.Project = "infra"; n.Sprint = "С1" })
	Must(t, ErrOnly(s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})))
	SetStatus(t, s, done, "done")
	Must(t, ErrOnly(s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "next", Author: "test"})))
	if tk, _ := s.Get(ctx, tail); tk.SprintName != "С2" {
		t.Fatalf("хвост: %+v", tk)
	}
	for name, p := range map[string]Patch{
		"из закрытого в бэклог":    {Sprint: Ptr("")},
		"из закрытого в следующий": {Sprint: Ptr(Itoa(nx.ID))},
		"в другой проект":          {Project: Ptr("other")},
		"оценка в SP":              {Points: PtrInt(5)},
	} {
		p.Author = "test"
		if _, err := s.Update(ctx, done, p); err == nil || !strings.Contains(err.Error(), "closed sprint \"С1\"") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Остальное — можно: заголовок, комментарий, статус по переходам.
	if _, err := s.Update(ctx, done, Patch{Title: Ptr("сделана (уточнено)"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if sp2, _ := s.Sprint(ctx, sp.ID); sp2.Points != 3 {
		t.Fatalf("SP закрытого спринта: %+v", sp2)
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
	s := NewTestStore(t)
	ctx := context.Background()
	act := MkSprint(t, s, "infra", "Акт", 0)
	MkSprint(t, s, "infra", "План", 0)
	free := Mk(t, s, "свободная", func(n *NewTask) { n.Project = "infra" })
	inAct := Mk(t, s, "в активном", func(n *NewTask) { n.Project = "infra"; n.Sprint = "Акт"; n.Points = PtrInt(2) })
	inPlan := Mk(t, s, "в плане", func(n *NewTask) { n.Project = "infra"; n.Sprint = "План" })
	tail := Mk(t, s, "хвост", func(n *NewTask) { n.Project = "infra"; n.Sprint = "Акт" })
	// В процессе владельца статус «в спринте, не начато» — категории backlog; воспроизводим это напрямую.
	for _, id := range []int64{inAct, inPlan, tail} {
		MustExec(t, s.DB, `UPDATE tasks SET status = 'todo' WHERE id = ?`, id)
	}
	if tk, _ := s.Get(ctx, inAct); tk.Category != "backlog" || tk.SprintName != "Акт" {
		t.Fatalf("предпосылка: %+v", tk)
	}
	ids := func() map[int64]bool {
		m := map[int64]bool{}
		for _, tk := range MustList(t, s, Filter{Backlog: true}) {
			m[tk.ID] = true
		}
		return m
	}
	if got := ids(); !got[free] || got[inAct] || got[inPlan] || got[tail] {
		t.Fatalf("бэклог: %v", got)
	}
	if _, err := s.Update(ctx, inAct, Patch{Sprint: Ptr(""), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); !got[inAct] {
		t.Fatalf("вынутая из спринта не вернулась в бэклог: %v", got)
	}
	Must(t, ErrOnly(s.StartSprint(ctx, act.ID, SprintInput{Author: "test"})))
	Must(t, ErrOnly(s.CompleteSprint(ctx, act.ID, CompleteInput{MoveTo: "backlog", Author: "test"})))
	if got := ids(); !got[tail] || got[inPlan] {
		t.Fatalf("после закрытия спринта: %v", got)
	}
	// Задача с неснятой ссылкой на закрытый спринт (вернулась в бэклог, sprint не обнулён) — в бэклоге.
	stuck := Mk(t, s, "осталась в закрытом", func(n *NewTask) { n.Project = "infra" })
	MustExec(t, s.DB, `UPDATE tasks SET sprint = ?, status = 'todo' WHERE id = ?`, act.ID, stuck)
	if tk, _ := s.Get(ctx, stuck); tk.SprintState != "closed" {
		t.Fatalf("предпосылка: %+v", tk)
	}
	if got := ids(); !got[stuck] {
		t.Fatalf("задача закрытого спринта не в бэклоге: %v", got)
	}
}
