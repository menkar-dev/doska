package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestVersionsLifecycle(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "other", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	v1 := MkVersion(t, s, "infra", "1.0", "2026-12-10")
	v2 := MkVersion(t, s, "infra", "1.1", "2026-12-20")
	vo := MkVersion(t, s, "other", "x1", "")
	for _, bad := range []string{"1.0", "12", "  "} {
		n := bad
		if _, err := s.CreateVersion(ctx, "infra", VersionInput{Name: &n, Author: "test"}); err == nil {
			t.Errorf("версия %q принята", bad)
		}
	}

	done := Mk(t, s, "готовая", func(n *NewTask) { n.Project = "infra"; n.FixVersion = "1.0"; n.Points = PtrInt(3) }, WithStatus("done"))
	open := Mk(t, s, "открытая", func(n *NewTask) { n.Project = "infra"; n.FixVersion = "1.0"; n.Points = PtrInt(5) })
	wip := Mk(t, s, "в работе", func(n *NewTask) { n.Project = "infra"; n.Points = PtrInt(2) }, WithStatus("in_progress"))
	gone := Mk(t, s, "отменённая", func(n *NewTask) { n.Project = "infra"; n.FixVersion = Itoa(v1.ID) }, WithStatus("cancelled"))
	if _, err := s.Update(ctx, wip, Patch{FixVersion: Ptr(Itoa(v1.ID)), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if !LogHas(t, s, wip, "Fix version: — → 1.0") {
		t.Fatal("установка версии не в журнале")
	}
	// Версия другого проекта — отказ; и мимо кода — триггер.
	if _, err := s.Update(ctx, wip, Patch{FixVersion: Ptr(Itoa(vo.ID)), Author: "test"}); err == nil {
		t.Fatal("версия чужого проекта принята")
	}
	if _, err := s.DB.Exec(`UPDATE tasks SET fix_version = ? WHERE id = ?`, vo.ID, wip); err == nil {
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
	if got := MustList(t, s, Filter{FixVersion: Itoa(v1.ID), IncludeArchived: true}); len(got) != 4 {
		t.Fatalf("фильтр по версии: %d", len(got))
	}
	if got := MustList(t, s, Filter{FixVersion: "1.0", Category: []string{"backlog"}}); len(got) != 1 || got[0].ID != open {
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
	if _, err := s.ReleaseVersion(ctx, v1.ID, ReleaseInput{MoveTo: Itoa(v1.ID), Author: "test"}); err == nil {
		t.Fatal("хвост в саму выпускаемую версию")
	}
	if _, err := s.ReleaseVersion(ctx, v1.ID, ReleaseInput{MoveTo: Itoa(vo.ID), Author: "test"}); err == nil {
		t.Fatal("хвост в версию чужого проекта")
	}
	res, err := s.ReleaseVersion(ctx, v1.ID, ReleaseInput{MoveTo: "next", Author: "test"})
	if err != nil || len(res.Moved) != 2 || res.MovedTo != "1.1" || res.Version.Status != "released" || res.Version.ReleaseDate != "2026-12-10" {
		t.Fatalf("выпуск: %v %+v", err, res)
	}
	for _, id := range []int64{open, wip} {
		tk, _ := s.Get(ctx, id)
		if tk.FixVersionID == nil || *tk.FixVersionID != v2.ID || !LogHas(t, s, id, "Fix version: 1.0 → 1.1 (release «1.0»)") {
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
	t3 := Mk(t, s, "в x1", func(n *NewTask) { n.Project = "other"; n.FixVersion = "x1" })
	if _, err := s.ReleaseVersion(ctx, vo.ID, ReleaseInput{MoveTo: "next", Author: "test"}); err == nil {
		t.Fatal("next без другой невыпущенной")
	}
	if _, err := s.ReleaseVersion(ctx, vo.ID, ReleaseInput{MoveTo: "none", ReleaseDate: "2026-12-31", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.Get(ctx, t3); tk.FixVersionID != nil || !LogHas(t, s, t3, "Fix version: x1 → — (release «x1»)") {
		t.Fatalf("none не снял версию: %+v", tk)
	}
	if v, _ := s.Version(ctx, vo.ID); v.ReleaseDate != "2026-12-31" || v.Status != "released" {
		t.Fatalf("дата выпуска: %+v", v)
	}

	// Перенос задачи в другой проект снимает версию.
	moved, err := s.Update(ctx, done, Patch{Project: Ptr("other"), Author: "test"})
	if err != nil || moved.FixVersionID != nil || !LogHas(t, s, done, "Fix version: 1.0 → —") {
		t.Fatalf("перенос не снял версию: %v %+v", err, moved)
	}
	// Удаление версии с задачами — с подтверждением числа.
	if err := s.DeleteVersion(ctx, v1.ID, 0, "test"); !errors.As(err, &ce) {
		t.Fatalf("удаление без подтверждения: %v", err)
	}
	Must(t, s.DeleteVersion(ctx, v1.ID, ce.Count, "test"))
	if tk, _ := s.Get(ctx, gone); tk.FixVersionID != nil || !LogHas(t, s, gone, "(version deleted)") {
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
	if _, err := s.CreateVersion(ctx, "infra", VersionInput{Name: Ptr("9.9"), Author: "test"}); err == nil {
		t.Fatal("версия в архивном проекте")
	}
	if _, err := s.UpdateVersion(ctx, v2.ID, VersionInput{Name: Ptr("1.1b"), Author: "test"}); err == nil {
		t.Fatal("правка версии архивного проекта")
	}
	if _, err := s.ReleaseVersion(ctx, v2.ID, ReleaseInput{MoveTo: "none", Author: "test"}); err == nil {
		t.Fatal("выпуск в архивном проекте")
	}
	if _, err := s.Update(ctx, open, Patch{FixVersion: Ptr(""), Author: "test"}); err == nil {
		t.Fatal("версию сняли с задачи архивного проекта")
	}
}
