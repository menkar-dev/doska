package web

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Настройка панели Backlog: по умолчанию включена, сохраняется, архив и чужой ключ отказываются,
// удаление проекта её снимает; правило «All projects» — включена хотя бы у одного видимого.
func TestBoardSettings(t *testing.T) {
	st, srv := checklistBoard(t)
	ctx := context.Background()
	if v := string(call(t, srv, "GET", "/api/projects/alpha/board", nil, 200)); !strings.Contains(v, `"show_backlog":true`) {
		t.Fatalf("по умолчанию: %s", v)
	}
	call(t, srv, "GET", "/api/projects/nope/board", nil, 404)
	call(t, srv, "PUT", "/api/projects/alpha/board", map[string]any{"author": "t"}, 400)
	call(t, srv, "PUT", "/api/projects/alpha/board", map[string]any{"show_backlog": false, "x": 1}, 400)
	call(t, srv, "PUT", "/api/projects/nope/board", map[string]any{"show_backlog": false}, 404)
	call(t, srv, "PUT", "/api/projects/alpha/board", map[string]any{"show_backlog": false, "author": "t"}, 200)
	if v := string(call(t, srv, "GET", "/api/projects/alpha/board", nil, 200)); !strings.Contains(v, `"show_backlog":false`) {
		t.Fatalf("после PUT: %s", v)
	}
	ps, err := st.Projects(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	var alpha, beta []*store.Project
	for _, p := range ps {
		switch p.Key {
		case "alpha":
			alpha = append(alpha, p)
		case "beta":
			beta = append(beta, p)
		}
	}
	if st.BoardBacklogShown(ctx, "alpha", nil) || !st.BoardBacklogShown(ctx, "beta", nil) {
		t.Fatal("по проекту")
	}
	if st.BoardBacklogShown(ctx, "", alpha) || !st.BoardBacklogShown(ctx, "", append(alpha, beta...)) {
		t.Fatal("All projects")
	}
	if _, err := st.ArchiveProject(ctx, "beta", true, "t"); err != nil {
		t.Fatal(err)
	}
	call(t, srv, "PUT", "/api/projects/beta/board", map[string]any{"show_backlog": false}, 400)
	if err := st.DeleteProject(ctx, "alpha", 0, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "alpha", Author: "t"}); err != nil {
		t.Fatal(err)
	}
	if v := string(call(t, srv, "GET", "/api/projects/alpha/board", nil, 200)); !strings.Contains(v, `"show_backlog":true`) {
		t.Fatalf("настройка пережила удаление проекта: %s", v)
	}
}

// «Группы по умолчанию»: по умолчанию развёрнуты, PUT меняет только присланные поля, отказ без обоих.
func TestBoardSettingsCollapseGroups(t *testing.T) {
	st, srv := checklistBoard(t)
	if v := string(call(t, srv, "GET", "/api/projects/alpha/board", nil, 200)); !strings.Contains(v, `"collapse_groups":false`) {
		t.Fatalf("по умолчанию: %s", v)
	}
	call(t, srv, "PUT", "/api/projects/alpha/board", map[string]any{"collapse_groups": true, "author": "t"}, 200)
	v := string(call(t, srv, "GET", "/api/projects/alpha/board", nil, 200))
	if !strings.Contains(v, `"collapse_groups":true`) || !strings.Contains(v, `"show_backlog":true`) {
		t.Fatalf("после PUT одного поля: %s", v)
	}
	call(t, srv, "PUT", "/api/projects/alpha/board", map[string]any{"show_backlog": false, "author": "t"}, 200)
	if v := string(call(t, srv, "GET", "/api/projects/alpha/board", nil, 200)); !strings.Contains(v, `"collapse_groups":true`) || !strings.Contains(v, `"show_backlog":false`) {
		t.Fatalf("show_backlog затёр collapse_groups: %s", v)
	}
	call(t, srv, "PUT", "/api/projects/alpha/board", map[string]any{"author": "t"}, 400)
	ps, _ := st.Projects(context.Background(), true)
	var alpha, beta []*store.Project
	for _, p := range ps {
		switch p.Key {
		case "alpha":
			alpha = append(alpha, p)
		case "beta":
			beta = append(beta, p)
		}
	}
	if !st.GroupsCollapsed(context.Background(), "alpha", nil) || st.GroupsCollapsed(context.Background(), "beta", nil) {
		t.Fatal("по проекту")
	}
	if !st.GroupsCollapsed(context.Background(), "", alpha) || st.GroupsCollapsed(context.Background(), "", append(alpha, beta...)) {
		t.Fatal("All projects: свёрнуты только если у всех видимых")
	}
}

// Параллельные частичные записи разных полей не затирают друг друга: слияние идёт внутри транзакции.
func TestBoardSettingsPartialWritesDoNotClobber(t *testing.T) {
	st, _ := checklistBoard(t)
	ctx := context.Background()
	yes, no := true, false
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); _, err := st.SetBoardSettings(ctx, "alpha", &no, nil, "t"); errs <- err }()
		go func() { defer wg.Done(); _, err := st.SetBoardSettings(ctx, "alpha", nil, &yes, "t"); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	c, err := st.BoardSettings(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if c.ShowBacklog || !c.CollapseGroups {
		t.Fatalf("одна запись затёрла другую: %+v", c)
	}
}
