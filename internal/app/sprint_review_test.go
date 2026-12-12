package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// спринт общий.
func TestBoardSharedSprintFilter(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	for _, k := range []string{"infra", "web"} {
		store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: k, Author: "test"})))
	}
	work := store.Mk(t, st, "работа в web", func(n *store.NewTask) { n.Project = "web" })
	store.SetStatus(t, st, work, "in_progress")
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
	sp, err := st.CreateSprint(ctx, store.SprintInput{Name: store.Ptr("Релизный"), Author: "test"})
	store.Must(t, err)
	_, err = st.StartSprint(ctx, sp.ID, store.SprintInput{Author: "test"})
	store.Must(t, err)
	other := store.Mk(t, st, "вне спринта", func(n *store.NewTask) { n.Project = "infra" })
	store.SetStatus(t, st, other, "in_progress")
	_, err = st.Update(ctx, work, store.Patch{Sprint: store.Ptr(store.Itoa(sp.ID)), Author: "test"})
	store.Must(t, err)

	// Спринт общий: шапка и задачи по любому проекту, по умолчанию — идущий.
	for _, path := range []string{"/", "/?project=web", "/?sprint=active", fmt.Sprintf("/?sprint=%d", sp.ID)} {
		_, page = do(t, "GET", srv.URL+path, "", withCk(ck))
		if !strings.Contains(page, ` sprint-head"`) || !strings.Contains(page, "Релизный") || !strings.Contains(page, "работа в web") ||
			strings.Contains(page, "вне спринта") {
			t.Fatalf("%s: доска идущего спринта", path)
		}
	}
	_, page = do(t, "GET", srv.URL+"/?sprint=", "", withCk(ck))
	if strings.Contains(page, ` sprint-head"`) || !strings.Contains(page, "вне спринта") {
		t.Fatal("sprint= пустой — вся доска")
	}
	_, page = do(t, "GET", srv.URL+"/?sprint=999", "", withCk(ck))
	if !strings.Contains(page, "sprint filter is cleared") || !strings.Contains(page, "вне спринта") {
		t.Fatal("несуществующий спринт: нет пояснения или пустая доска")
	}
}

// имя спринта правится из заголовка; приоритет — в шапке задачи.
func TestSprintRenameButtonAndPriorityChip(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"})))
	sp, err := st.CreateSprint(ctx, store.SprintInput{Name: store.Ptr("Первый"), Author: "test"})
	store.Must(t, err)
	ck := login(t, srv)
	_, page := do(t, "GET", srv.URL+"/sprints?project=infra", "", withCk(ck))
	if !strings.Contains(page, fmt.Sprintf(`data-sprint-edit-open="%d"`, sp.ID)) {
		t.Fatal("в заголовке запланированного спринта нет карандаша правки")
	}
	_, err = st.StartSprint(ctx, sp.ID, store.SprintInput{Author: "test"})
	store.Must(t, err)
	_, page = do(t, "GET", srv.URL+"/sprints?project=infra", "", withCk(ck))
	if !strings.Contains(page, fmt.Sprintf(`data-sprint-edit-open="%d"`, sp.ID)) {
		t.Fatal("в заголовке идущего спринта нет карандаша правки")
	}
	id := store.Mk(t, st, "задача", func(n *store.NewTask) { n.Project = "infra"; n.Priority = "P1" })
	tk, err := st.Get(ctx, id)
	store.Must(t, err)
	_, page = do(t, "GET", srv.URL+tk.URL(), "", withCk(ck))
	// Приоритет — поле панели справа: значение и выбор на месте.
	head := page[strings.Index(page, `data-field="priority"`):]
	head = head[:strings.Index(head, `data-field="assignee"`)]
	if !strings.Contains(head, `<span class="prio p1">P1</span> High`) || !strings.Contains(head, `data-value="P1" data-label="P1" aria-selected="true"`) {
		t.Fatal("приоритета нет в панели полей задачи")
	}
}
