package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// DOSKA-31: спринт общий. Доска без параметра sprint открывается на идущем
// спринте; sprint= пустой — вся доска; несуществующий спринт и active без
// идущего снимаются с пояснением.
func TestBoardSharedSprintFilter(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	for _, k := range []string{"infra", "web"} {
		must(t, errOnly(st.CreateProject(ctx, ProjectInput{Key: k, Author: "test"})))
	}
	work := mk(t, st, "работа в web", func(n *NewTask) { n.Project = "web" })
	setStatus(t, st, work, "in_progress")
	ck := login(t, srv)

	// Идущего спринта нет — вся доска, без пояснения; sprint=active — с пояснением.
	_, page := do(t, "GET", srv.URL+"/", "", withCk(ck))
	if strings.Contains(page, "no active sprint") || !strings.Contains(page, "работа в web") {
		t.Fatal("без идущего спринта доска должна быть целиком и без пояснения")
	}
	_, page = do(t, "GET", srv.URL+"/?project=web&sprint=active", "", withCk(ck))
	if !strings.Contains(page, "no active sprint") || !strings.Contains(page, "работа в web") {
		t.Fatal("sprint=active без идущего спринта — пустая доска без пояснения")
	}
	sp, err := st.CreateSprint(ctx, SprintInput{Name: ptr("Релизный"), Author: "test"})
	must(t, err)
	_, err = st.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})
	must(t, err)
	other := mk(t, st, "вне спринта", func(n *NewTask) { n.Project = "infra" })
	setStatus(t, st, other, "in_progress")
	_, err = st.Update(ctx, work, Patch{Sprint: ptr(itoa(sp.ID)), Author: "test"})
	must(t, err)

	// Спринт общий: шапка и задачи по любому проекту, по умолчанию — идущий.
	for _, path := range []string{"/", "/?project=web", "/?sprint=active", fmt.Sprintf("/?sprint=%d", sp.ID)} {
		_, page = do(t, "GET", srv.URL+path, "", withCk(ck))
		if !strings.Contains(page, `class="sprint-head"`) || !strings.Contains(page, "Релизный") || !strings.Contains(page, "работа в web") ||
			strings.Contains(page, "вне спринта") {
			t.Fatalf("%s: доска идущего спринта", path)
		}
	}
	_, page = do(t, "GET", srv.URL+"/?sprint=", "", withCk(ck))
	if strings.Contains(page, `class="sprint-head"`) || !strings.Contains(page, "вне спринта") {
		t.Fatal("sprint= пустой — вся доска")
	}
	_, page = do(t, "GET", srv.URL+"/?sprint=999", "", withCk(ck))
	if !strings.Contains(page, "sprint filter is cleared") || !strings.Contains(page, "вне спринта") {
		t.Fatal("несуществующий спринт: нет пояснения или пустая доска")
	}
}

// BOARD-29: длинное имя при «в новый спринт», объём закрытого, даты идущего.
func TestSprintReviewFixes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	long := strings.Repeat("д", 60)
	sp, err := s.CreateSprint(ctx, SprintInput{Name: &long, Author: "test"})
	must(t, err)
	done := mk(t, s, "сделана", func(n *NewTask) { n.Project = "infra"; five := 5; n.Points = &five; n.Sprint = fmt.Sprint(sp.ID) })
	mk(t, s, "хвост", func(n *NewTask) { n.Project = "infra"; three := 3; n.Points = &three; n.Sprint = fmt.Sprint(sp.ID) })
	_, err = s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})
	must(t, err)

	// Идущему спринту начало не меняют и конец не снимают; конец сдвигается.
	if _, err := s.UpdateSprint(ctx, sp.ID, SprintInput{StartDate: ptr("2099-01-01"), Author: "test"}); err == nil {
		t.Fatal("начало идущего спринта изменилось")
	}
	if _, err := s.UpdateSprint(ctx, sp.ID, SprintInput{EndDate: ptr(""), Author: "test"}); err == nil {
		t.Fatal("конец идущего спринта снят")
	}
	if _, err := s.UpdateSprint(ctx, sp.ID, SprintInput{EndDate: ptr("2099-12-31"), Author: "test"}); err != nil {
		t.Fatalf("сдвиг конца идущего: %v", err)
	}

	setStatus(t, s, done, "done")
	res, err := s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "new", Author: "test"})
	if err != nil {
		t.Fatalf("завершение в новый спринт с длинным именем: %v", err)
	}
	if n := len([]rune(res.MovedTo)); n > sprintNameMax || !strings.Contains(res.MovedTo, "(продолжение)") {
		t.Fatalf("имя хвоста: %q (%d)", res.MovedTo, n)
	}
	closed, err := s.Sprint(ctx, sp.ID)
	must(t, err)
	if closed.DonePoints != 5 || closed.Points != 8 {
		t.Fatalf("закрытый: сделано %d из %d, ждали 5 из 8", closed.DonePoints, closed.Points)
	}
}

// BOARD-33: имя спринта правится из заголовка; BOARD-32: приоритет — в шапке задачи.
func TestSprintRenameButtonAndPriorityChip(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	must(t, errOnly(st.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
	sp, err := st.CreateSprint(ctx, SprintInput{Name: ptr("Первый"), Author: "test"})
	must(t, err)
	ck := login(t, srv)
	_, page := do(t, "GET", srv.URL+"/sprints?project=infra", "", withCk(ck))
	if !strings.Contains(page, fmt.Sprintf(`data-sprint-rename="%d" data-name="Первый"`, sp.ID)) {
		t.Fatal("в заголовке запланированного спринта нет переименования")
	}
	_, err = st.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})
	must(t, err)
	_, page = do(t, "GET", srv.URL+"/sprints?project=infra", "", withCk(ck))
	if !strings.Contains(page, fmt.Sprintf(`data-sprint-rename="%d"`, sp.ID)) {
		t.Fatal("в заголовке идущего спринта нет переименования")
	}
	id := mk(t, st, "задача", func(n *NewTask) { n.Project = "infra"; n.Priority = "P1" })
	tk, err := st.Get(ctx, id)
	must(t, err)
	_, page = do(t, "GET", srv.URL+tk.URL(), "", withCk(ck))
	// С DOSKA-54 приоритет — поле панели справа: значение и выбор на месте.
	head := page[strings.Index(page, `data-field="priority"`):]
	head = head[:strings.Index(head, `data-field="assignee"`)]
	if !strings.Contains(head, `<span class="prio p1">P1</span> High`) || !strings.Contains(head, `data-value="P1" data-label="P1" aria-selected="true"`) {
		t.Fatal("приоритета нет в панели полей задачи")
	}
}
