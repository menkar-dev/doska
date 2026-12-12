package app

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

var groupKeyRe = regexp.MustCompile(`data-group="([^"]+)"`)

func groupKeys(page string) []string {
	var out []string
	for _, m := range groupKeyRe.FindAllStringSubmatch(page, -1) {
		out = append(out, m[1])
	}
	return out
}

// Порядок групп, «без эпика» последней, прогресс эпика по всем его задачам, а не по видимым.
func TestListGroupsEpicOrderAndProgress(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "grp", Author: "test"})))
	mk := func(n store.NewTask) *store.Task {
		t.Helper()
		n.Project, n.Author = "grp", "test"
		task, err := st.Create(ctx, n)
		store.Must(t, err)
		return task
	}
	e1 := mk(store.NewTask{Type: "epic", Title: "Первый эпик"})
	e2 := mk(store.NewTask{Type: "epic", Title: "Второй эпик"})
	mk(store.NewTask{Title: "вне эпика", Points: store.PtrInt(2)})
	mk(store.NewTask{Title: "во втором", Parent: e2.ID, Points: store.PtrInt(1)})
	mk(store.NewTask{Title: "в первом", Parent: e1.ID, Points: store.PtrInt(5)})
	hidden := mk(store.NewTask{Title: "закрыта, в списке не видна", Parent: e1.ID, Points: store.PtrInt(3)})
	_, err := st.Update(ctx, hidden.ID, store.Patch{Status: store.Ptr("done")})
	store.Must(t, err)

	ck := login(t, srv)
	_, page := do(t, "GET", srv.URL+"/backlog?group=epic", "", withCk(ck))
	keys := groupKeys(page)
	want := []string{"e" + store.Itoa(e1.ID), "e" + store.Itoa(e2.ID), "none"}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("порядок групп %v, ждали %v", keys, want)
	}
	i := strings.Index(page, `data-group="e`+store.Itoa(e1.ID)+`"`)
	head := page[i : i+strings.Index(page[i:], "</section>")]
	// закрытые 3 SP из 8 по эпику целиком: 37%, хотя в списке виден только один открытый
	if !strings.Contains(head, "37%") {
		t.Fatalf("прогресс эпика должен считаться по всем его задачам (37%%):\n%s", head)
	}
	if !strings.Contains(head, "1 issue") || strings.Contains(head, "закрыта") {
		t.Fatalf("в группе одна открытая задача:\n%s", head)
	}
}

func TestListGroupsAssigneeAndStatusOrder(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "grp", Author: "test"})))
	for _, a := range []string{"zed", "", "alpha"} {
		_, err := st.Create(ctx, store.NewTask{Title: "t " + a, Project: "grp", Assignee: a, Author: "test"})
		store.Must(t, err)
	}
	ck := login(t, srv)
	_, page := do(t, "GET", srv.URL+"/backlog?group=assignee", "", withCk(ck))
	if got := strings.Join(groupKeys(page), ","); got != "a:alpha,a:zed,none" {
		t.Fatalf("исполнители по имени, «не назначены» последними: %s", got)
	}
	_, page = do(t, "GET", srv.URL+"/backlog?group=bogus", "", withCk(ck))
	if len(groupKeys(page)) != 0 {
		t.Fatalf("неизвестный режим — без группировки: %v", groupKeys(page))
	}
	_, page = do(t, "GET", srv.URL+"/backlog?group=status", "", withCk(ck))
	if len(groupKeys(page)) == 0 || !strings.Contains(groupKeys(page)[0], "s:") {
		t.Fatalf("группы по статусу: %v", groupKeys(page))
	}
}
