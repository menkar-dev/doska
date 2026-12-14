package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Сервис проектов на настоящей базе: JSON-форма DTO, настройки доски и чеклистов, видимость.

func TestProjectServiceLifecycle(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	ps := New(st).Projects()

	p, err := ps.Create(ctx, ProjectInputDTO{Key: "web", Name: store.Ptr("Веб"), Author: "claude-a"})
	store.Must(t, err)
	b, _ := json.Marshal(p)
	var keys map[string]any
	store.Must(t, json.Unmarshal(b, &keys))
	for _, k := range []string{"key", "prefix", "name", "color", "workflow_id", "workflow", "archived", "open_tasks", "tasks"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("в JSON проекта нет поля %q: %s", k, b)
		}
	}
	if _, ok := keys["archived_at"]; ok {
		t.Errorf("archived_at у живого проекта не отдаётся: %s", b)
	}
	if _, err := ps.Create(ctx, ProjectInputDTO{Key: "web"}); !errors.Is(err, i18n.ErrConflict) {
		t.Errorf("дубль ключа — конфликт: %v", err)
	}

	// Настройки доски: умолчание, частичная запись, неизвестный проект.
	if c, err := ps.BoardSettings(ctx, "web"); err != nil || !c.ShowBacklog || c.CollapseGroups {
		t.Errorf("умолчание: %+v, %v", c, err)
	}
	off := false
	if c, err := ps.SetBoardSettings(ctx, "web", &off, nil, "claude-a"); err != nil || c.ShowBacklog {
		t.Errorf("show_backlog=false: %+v, %v", c, err)
	}
	if _, err := ps.SetBoardSettings(ctx, "web", nil, nil, "claude-a"); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("без полей — отказ: %v", err)
	}
	if _, err := ps.BoardSettings(ctx, "nope"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет проекта: %v", err)
	}
	if !ps.BoardBacklogShown(ctx, "", nil) || ps.BoardBacklogShown(ctx, "web", nil) {
		t.Error("панель: без проекта и видимых — показана, у web выключена")
	}

	// Чеклисты проекта.
	v, err := ps.SetChecklists(ctx, "web", map[string]ChecklistCfgDTO{store.FieldDoD: {Enabled: true, Mode: "warn"}}, "claude-a")
	if err != nil || !v[store.FieldDoD].Enabled || v[store.FieldDoD].Mode != "warn" || v[store.FieldDoR].Mode != "none" {
		t.Errorf("чеклисты: %+v, %v", v, err)
	}
	if _, err := ps.SetChecklists(ctx, "web", map[string]ChecklistCfgDTO{"cf_x": {}}, "claude-a"); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("неизвестное поле: %v", err)
	}

	// Архив: правки и настройки заперты, из архива можно вернуть.
	if a, err := ps.Archive(ctx, "web", false, "claude-a"); err != nil || !a.Archived || a.ArchivedAt == "" {
		t.Errorf("архив: %+v, %v", a, err)
	}
	if _, err := ps.SetBoardSettings(ctx, "web", &off, nil, "claude-a"); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("настройки архивного: %v", err)
	}
	if l, _ := ps.List(ctx, false); len(l) != 0 {
		t.Errorf("архивный скрыт: %v", l)
	}
	if l, _ := ps.List(ctx, true); len(l) != 1 {
		t.Errorf("с архивными: %v", l)
	}
	if u, err := ps.Unarchive(ctx, "web", "claude-a"); err != nil || u.Archived {
		t.Errorf("из архива: %+v, %v", u, err)
	}

	// Удаление уносит настройки: новый проект с тем же ключом стартует с умолчаний.
	store.Must(t, ps.Delete(ctx, "web", 0, "claude-a"))
	if _, err := ps.Get(ctx, "web"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("после удаления: %v", err)
	}
	if _, err := ps.Create(ctx, ProjectInputDTO{Key: "web"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := ps.BoardSettings(ctx, "web"); !c.ShowBacklog {
		t.Errorf("настройки удалённого проекта пережили его: %+v", c)
	}
	if v, _ := ps.Checklists(ctx, "web"); v[store.FieldDoD].Enabled {
		t.Errorf("чеклисты удалённого проекта пережили его: %+v", v)
	}
}
