package service

import (
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Метки на настоящей базе: сервис, репозиторий и сценарии вместе.
func TestLabelServiceWithStore(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	ctx := t.Context()
	svc := New(st).Labels()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "inf", Author: "test"})))
	name := "Интерфейс"
	ui, err := svc.Create(ctx, LabelInputDTO{Key: "ui", Name: &name, Author: "test"})
	store.Must(t, err)
	if ui.Name != name || ui.Usage != 0 {
		t.Errorf("созданная: %+v", ui)
	}
	_, err = svc.Create(ctx, LabelInputDTO{Key: "web", Author: "test"})
	store.Must(t, err)
	if _, err := svc.Create(ctx, LabelInputDTO{Key: "ui", Author: "test"}); !errors.Is(err, i18n.ErrConflict) {
		t.Errorf("повтор ключа: %v", err)
	}
	upper := "ИНТЕРФЕЙС"
	if _, err := svc.Update(ctx, "web", LabelInputDTO{Name: &upper, Author: "test"}); !errors.Is(err, i18n.ErrConflict) {
		t.Errorf("имя без учёта регистра занято: %v", err)
	}

	// Слияние: задача переезжает на целевую метку, счётчик считается по task_tags.
	store.Mk(t, st, "T", func(n *store.NewTask) { n.Project = "inf"; n.Tags = []string{"web"} })
	m, err := svc.Merge(ctx, "web", "ui", "test")
	store.Must(t, err)
	if m.Key != "ui" || m.Usage != 1 || m.Skipped != 0 {
		t.Errorf("после слияния: %+v", m)
	}
	if _, err := svc.Get(ctx, "web"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("исходная метка удалена: %v", err)
	}
	if _, err := svc.Delete(ctx, "ui", 0, "test"); err == nil {
		t.Error("удаление без подтверждения числа задач")
	}
	if _, err := svc.Delete(ctx, "ui", 1, "test"); err != nil {
		t.Errorf("удаление: %v", err)
	}
	if ls, err := svc.List(ctx); err != nil || len(ls) != 0 {
		t.Errorf("меток не осталось: %v %v", ls, err)
	}
}
