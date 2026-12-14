package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Сервис фильтров на настоящей базе: права записи, DTO и upsert по имени.

func TestFilterServiceLifecycle(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	fs := New(st).Filters()

	f, err := fs.Create(ctx, FilterInputDTO{Name: store.Ptr("Баги"), JQL: store.Ptr("type = bug"), Author: "claude-a"})
	store.Must(t, err)
	b, _ := json.Marshal(f)
	var keys map[string]any
	store.Must(t, json.Unmarshal(b, &keys))
	for _, k := range []string{"id", "name", "jql", "author", "created_at", "updated_at"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("в JSON фильтра нет поля %q: %s", k, b)
		}
	}
	if _, err := fs.Create(ctx, FilterInputDTO{Name: store.Ptr("баги"), JQL: store.Ptr("type = bug")}); !errors.Is(err, i18n.ErrConflict) {
		t.Errorf("дубль имени — конфликт: %v", err)
	}
	if _, err := fs.Create(ctx, FilterInputDTO{Name: store.Ptr("x"), JQL: store.Ptr("colour = red")}); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("неразбираемый запрос — отказ: %v", err)
	}

	// По токену правит только автор; администратор в интерфейсе — любой.
	if _, err := fs.Update(ctx, f.ID, FilterInputDTO{JQL: store.Ptr("type = story"), Author: "claude-b"}); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("чужой фильтр по токену: %v", err)
	}
	ui := WithActor(ctx, Actor{Via: ViaUI, Admin: true})
	if g, err := fs.Update(ui, f.ID, FilterInputDTO{JQL: store.Ptr("type = story"), Author: "claude-b"}); err != nil || g.JQL != "type = story" {
		t.Errorf("администратор в интерфейсе: %v, %v", g, err)
	}

	// Save: тот же фильтр по имени — запрос заменяется, новое имя — создаётся.
	g, err := fs.Save(ui, "баги", "type = task", "claude-a")
	if err != nil || g.ID != f.ID || g.JQL != "type = task" {
		t.Errorf("save по имени: %v, %v", g, err)
	}
	h, err := fs.Save(ctx, "Новый", "type = bug", "claude-a")
	if err != nil || h.ID == f.ID {
		t.Errorf("save нового: %v, %v", h, err)
	}

	l, err := fs.List(ctx)
	if err != nil || len(l) != 2 || l[0].Name != "Баги" {
		t.Errorf("список: %v, %v", l, err)
	}
	if n := fs.Counts(ctx, l, false); len(n) != 2 {
		t.Errorf("счётчики: %v", n)
	}

	if _, err := fs.DeleteByRef(ctx, "баги", "claude-b"); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("удалить чужой по токену: %v", err)
	}
	if d, err := fs.DeleteByRef(ui, "баги", "владелец"); err != nil || d.ID != f.ID {
		t.Errorf("удаление: %v, %v", d, err)
	}
	if _, err := fs.Get(ctx, "баги"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("после удаления — NotFound: %v", err)
	}
}
