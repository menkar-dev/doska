package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func mkVersion(t *testing.T, s *Store, project, name, rel string) *Version {
	t.Helper()
	v, err := s.CreateVersion(context.Background(), project, VersionInput{Name: &name, ReleaseDate: &rel, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVersionsLifecycle(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	v1 := mkVersion(t, s, "infra", "1.0", "2026-12-10")
	v2 := mkVersion(t, s, "infra", "1.1", "2026-12-20")
	vo := mkVersion(t, s, "other", "x1", "")
	for _, bad := range []string{"1.0", "12", "  "} {
		n := bad
		if _, err := s.CreateVersion(ctx, "infra", VersionInput{Name: &n, Author: "test"}); err == nil {
			t.Errorf("версия %q принята", bad)
		}
	}

	done := mk(t, s, "готовая", func(n *NewTask) { n.Project = "infra"; n.FixVersion = "1.0"; n.Points = ptrInt(3) }, withStatus("done"))
	open := mk(t, s, "открытая", func(n *NewTask) { n.Project = "infra"; n.FixVersion = "1.0"; n.Points = ptrInt(5) })
	wip := mk(t, s, "в работе", func(n *NewTask) { n.Project = "infra"; n.Points = ptrInt(2) }, withStatus("in_progress"))
	gone := mk(t, s, "отменённая", func(n *NewTask) { n.Project = "infra"; n.FixVersion = itoa(v1.ID) }, withStatus("cancelled"))
	if _, err := s.Update(ctx, wip, Patch{FixVersion: ptr(itoa(v1.ID)), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if !logHas(t, s, wip, "Fix version: — → 1.0") {
		t.Fatal("установка версии не в журнале")
	}
	// Версия другого проекта — отказ; и мимо кода — триггер.
	if _, err := s.Update(ctx, wip, Patch{FixVersion: ptr(itoa(vo.ID)), Author: "test"}); err == nil {
		t.Fatal("версия чужого проекта принята")
	}
	if _, err := s.db.Exec(`UPDATE tasks SET fix_version = ? WHERE id = ?`, vo.ID, wip); err == nil {
		t.Fatal("триггер пропустил версию чужого проекта")
	}
	if _, err := s.Create(ctx, NewTask{Title: "без проекта", FixVersion: "1.0", Author: "test"}); err == nil {
		t.Fatal("версия у задачи без проекта")
	}

	v, _ := s.Version(ctx, v1.ID)
	// Отменённая не считается: 3 задачи, готова 1; SP 3/10.
	if v.Tasks != 3 || v.Done != 1 || v.Open != 2 || v.Points != 10 || v.DonePoints != 3 || v.Percent() != 30 {
		t.Fatalf("прогресс: %+v", v)
	}
	if got := mustList(t, s, Filter{FixVersion: itoa(v1.ID), IncludeArchived: true}); len(got) != 4 {
		t.Fatalf("фильтр по версии: %d", len(got))
	}
	if got := mustList(t, s, Filter{FixVersion: "1.0", Category: []string{"backlog"}}); len(got) != 1 || got[0].ID != open {
		t.Fatalf("фильтр по имени версии: %+v", got)
	}

	// Выпуск с незакрытыми без выбора — отказ со списком; ничего не меняется.
	_, err := s.ReleaseVersion(ctx, v1.ID, ReleaseInput{Author: "test"})
	var ce *ConfirmError
	if !errors.As(err, &ce) || ce.Count != 2 || !strings.Contains(ce.Msg, "\"1.1\"") {
		t.Fatalf("выпуск без выбора: %v", err)
	}
	if v, _ := s.Version(ctx, v1.ID); v.Status != "unreleased" {
		t.Fatal("версия выпущена без выбора")
	}
	if _, err := s.ReleaseVersion(ctx, v1.ID, ReleaseInput{MoveTo: itoa(v1.ID), Author: "test"}); err == nil {
		t.Fatal("хвост в саму выпускаемую версию")
	}
	if _, err := s.ReleaseVersion(ctx, v1.ID, ReleaseInput{MoveTo: itoa(vo.ID), Author: "test"}); err == nil {
		t.Fatal("хвост в версию чужого проекта")
	}
	res, err := s.ReleaseVersion(ctx, v1.ID, ReleaseInput{MoveTo: "next", Author: "test"})
	if err != nil || len(res.Moved) != 2 || res.MovedTo != "1.1" || res.Version.Status != "released" || res.Version.ReleaseDate != "2026-12-10" {
		t.Fatalf("выпуск: %v %+v", err, res)
	}
	for _, id := range []int64{open, wip} {
		tk, _ := s.Get(ctx, id)
		if tk.FixVersionID == nil || *tk.FixVersionID != v2.ID || !logHas(t, s, id, "Fix version: 1.0 → 1.1 (release «1.0»)") {
			t.Fatalf("#%d не переехала в 1.1: %+v", id, tk)
		}
	}
	for _, id := range []int64{done, gone} {
		if tk, _ := s.Get(ctx, id); tk.FixVersion != "1.0" {
			t.Fatalf("закрытая #%d уехала из выпущенной: %+v", id, tk)
		}
	}
	if _, err := s.ReleaseVersion(ctx, v1.ID, ReleaseInput{MoveTo: "none", Author: "test"}); err == nil {
		t.Fatal("повторный выпуск")
	}
	if _, err := s.UnreleaseVersion(ctx, v1.ID, "test"); err != nil {
		t.Fatal(err)
	}
	// Единственная невыпущенная версия проекта: «next» некуда, none — снимает.
	t3 := mk(t, s, "в x1", func(n *NewTask) { n.Project = "other"; n.FixVersion = "x1" })
	if _, err := s.ReleaseVersion(ctx, vo.ID, ReleaseInput{MoveTo: "next", Author: "test"}); err == nil {
		t.Fatal("next без другой невыпущенной")
	}
	if _, err := s.ReleaseVersion(ctx, vo.ID, ReleaseInput{MoveTo: "none", ReleaseDate: "2026-12-31", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.Get(ctx, t3); tk.FixVersionID != nil || !logHas(t, s, t3, "Fix version: x1 → — (release «x1»)") {
		t.Fatalf("none не снял версию: %+v", tk)
	}
	if v, _ := s.Version(ctx, vo.ID); v.ReleaseDate != "2026-12-31" || v.Status != "released" {
		t.Fatalf("дата выпуска: %+v", v)
	}

	// Перенос задачи в другой проект снимает версию.
	moved, err := s.Update(ctx, done, Patch{Project: ptr("other"), Author: "test"})
	if err != nil || moved.FixVersionID != nil || !logHas(t, s, done, "Fix version: 1.0 → —") {
		t.Fatalf("перенос не снял версию: %v %+v", err, moved)
	}
	// Удаление версии с задачами — с подтверждением числа.
	if err := s.DeleteVersion(ctx, v1.ID, 0, "test"); !errors.As(err, &ce) {
		t.Fatalf("удаление без подтверждения: %v", err)
	}
	must(t, s.DeleteVersion(ctx, v1.ID, ce.Count, "test"))
	if tk, _ := s.Get(ctx, gone); tk.FixVersionID != nil || !logHas(t, s, gone, "(version deleted)") {
		t.Fatalf("удаление версии: %+v", tk)
	}
	a, _ := s.Audit(ctx, 20)
	if !strings.Contains(a[0].Text, "deleted") {
		t.Fatalf("журнал настроек: %+v", a[0])
	}

	// Архивный проект: версии и версии задач только для чтения.
	if _, err := s.ArchiveProject(ctx, "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateVersion(ctx, "infra", VersionInput{Name: ptr("9.9"), Author: "test"}); err == nil {
		t.Fatal("версия в архивном проекте")
	}
	if _, err := s.UpdateVersion(ctx, v2.ID, VersionInput{Name: ptr("1.1b"), Author: "test"}); err == nil {
		t.Fatal("правка версии архивного проекта")
	}
	if _, err := s.ReleaseVersion(ctx, v2.ID, ReleaseInput{MoveTo: "none", Author: "test"}); err == nil {
		t.Fatal("выпуск в архивном проекте")
	}
	if _, err := s.Update(ctx, open, Patch{FixVersion: ptr(""), Author: "test"}); err == nil {
		t.Fatal("версию сняли с задачи архивного проекта")
	}
}

func ptrInt(v int) *int { return &v }

func TestVersionsOverRESTAndMCP(t *testing.T) {
	srv := newTestServer(t)
	var v1, v2 Version
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "release_date": "2026-12-10", "author": "владелец"}, 201), &v1)
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.1", "author": "владелец"}, 201), &v2)
	call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "author": "владелец"}, 409)
	var tk Task
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "fix_version": v1.ID, "estimate": 3, "author": "владелец"}, 201), &tk)
	if tk.FixVersion != "1.0" {
		t.Fatalf("создание с версией: %+v", tk)
	}
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "b", "project": "infra", "fix_version": "1.0", "author": "владелец"}, 201)
	var list struct{ Tasks []Task }
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?fix_version="+itoa(v1.ID), nil, 200), &list)
	if len(list.Tasks) != 2 {
		t.Fatalf("фильтр fix_version: %d", len(list.Tasks))
	}
	body := call(t, srv, "POST", "/api/versions/"+itoa(v1.ID)+"/release", map[string]any{"author": "владелец"}, 409)
	if !strings.Contains(string(body), `"confirm_required":true`) || !strings.Contains(string(body), `"count":2`) {
		t.Fatalf("выпуск без выбора: %s", body)
	}

	// MCP: список, заведение, смена версии задачи по имени, выпуск с переносом.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_versions", "arguments": map[string]any{"project": "infra"}}))
	if isErr || !strings.Contains(txt, `"name": "1.1"`) || !strings.Contains(txt, `"tasks": 2`) {
		t.Fatalf("list_versions: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_version", "arguments": map[string]any{
		"project": "infra", "name": "2.0", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"name": "2.0"`) {
		t.Fatalf("create_version: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
		"id": "INF-1", "fix_version": "2.0", "author": "claude-test", "verbose": true}}))
	if isErr || !strings.Contains(txt, `"fix_version": "2.0"`) {
		t.Fatalf("update_task fix_version: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "release_version", "arguments": map[string]any{
		"version": "1.0", "project": "infra", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "1 unfinished issues") {
		t.Fatalf("release_version без выбора: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "release_version", "arguments": map[string]any{
		"version": itoa(v1.ID), "move_unfinished_to": "next", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"moved_to": "1.1"`) || !strings.Contains(txt, `"status": "released"`) {
		t.Fatalf("release_version: %s", txt)
	}

	// Интерфейс: страница релизов и поле на задаче.
	page := string(call(t, srv, "GET", "/releases?project=infra", nil, 200))
	for _, want := range []string{"released", "data-release=\"" + itoa(v2.ID) + "\"", "Create release", "to &#34;2.0&#34;"} {
		if !strings.Contains(page, want) {
			t.Fatalf("страница релизов: нет %q", want)
		}
	}
	page = string(call(t, srv, "GET", "/browse/INF-2", nil, 200))
	if !strings.Contains(page, `data-field="fix_version"`) || !strings.Contains(page, `<span class="ver">1.1</span>`) {
		t.Fatal("страница задачи: нет релиза")
	}
	page = string(call(t, srv, "GET", "/backlog?project=infra", nil, 200))
	if !strings.Contains(page, `aria-label="Release"`) {
		t.Fatal("бэклог проекта: нет фильтра по релизу")
	}
}
