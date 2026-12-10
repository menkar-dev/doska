package main

import (
	"context"
	"regexp"
	"strings"
	"testing"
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
	must(t, errOnly(st.CreateProject(ctx, ProjectInput{Key: "grp", Author: "test"})))
	mk := func(n NewTask) *Task {
		t.Helper()
		n.Project, n.Author = "grp", "test"
		task, err := st.Create(ctx, n)
		must(t, err)
		return task
	}
	e1 := mk(NewTask{Type: "epic", Title: "Первый эпик"})
	e2 := mk(NewTask{Type: "epic", Title: "Второй эпик"})
	mk(NewTask{Title: "вне эпика", Points: ptrInt(2)})
	mk(NewTask{Title: "во втором", Parent: e2.ID, Points: ptrInt(1)})
	mk(NewTask{Title: "в первом", Parent: e1.ID, Points: ptrInt(5)})
	hidden := mk(NewTask{Title: "закрыта, в списке не видна", Parent: e1.ID, Points: ptrInt(3)})
	_, err := st.Update(ctx, hidden.ID, Patch{Status: ptr("done")})
	must(t, err)

	ck := login(t, srv)
	_, page := do(t, "GET", srv.URL+"/backlog?group=epic", "", withCk(ck))
	keys := groupKeys(page)
	want := []string{"e" + itoa(e1.ID), "e" + itoa(e2.ID), "none"}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("порядок групп %v, ждали %v", keys, want)
	}
	i := strings.Index(page, `data-group="e`+itoa(e1.ID)+`"`)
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
	must(t, errOnly(st.CreateProject(ctx, ProjectInput{Key: "grp", Author: "test"})))
	for _, a := range []string{"zed", "", "alpha"} {
		_, err := st.Create(ctx, NewTask{Title: "t " + a, Project: "grp", Assignee: a, Author: "test"})
		must(t, err)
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
