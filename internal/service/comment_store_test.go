package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Комментарии и лента на настоящей базе: сервис, репозиторий журнала и сценарии вместе.
func TestCommentServiceWithStore(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	ctx := t.Context()
	svc := New(st).Comments()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "inf", Author: "test"})))
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "sec", Author: "test"})))
	open := store.Mk(t, st, "открытая", func(n *store.NewTask) { n.Project = "inf" })
	hidden := store.Mk(t, st, "скрытая", func(n *store.NewTask) { n.Project = "sec" })

	e, err := svc.Add(ctx, open, "claude-a", " первый ")
	store.Must(t, err)
	js, _ := json.Marshal(e)
	if !strings.HasPrefix(string(js), `{"id":`) || !strings.Contains(string(js), `,"kind":"comment","author":"claude-a","text":"первый","at":"`) ||
		strings.Contains(string(js), "edited_at") || strings.Contains(string(js), "revisions") {
		t.Errorf("JSON-форма записи: %s", js)
	}
	if _, err := svc.Add(ctx, 999, "claude-a", "x"); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("нет задачи: %v", err)
	}
	if _, err := svc.Edit(ctx, e.ID, "claude-b", "чужое", nil); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("чужая правка: %v", err)
	}
	ed, err := svc.Edit(ctx, e.ID, "claude-a", "второй", nil)
	if err != nil || ed.Revisions != 1 || ed.EditedAt == "" {
		t.Errorf("правка: %+v %v", ed, err)
	}
	h, err := svc.History(ctx, e.ID)
	if err != nil || h.Entry.Text != "второй" || len(h.Revisions) != 1 || h.Revisions[0].Text != "первый" {
		t.Errorf("история: %+v %v", h, err)
	}
	js, _ = json.Marshal(h)
	if !strings.HasPrefix(string(js), `{"entry":{`) || !strings.Contains(string(js), `"revisions":[{"text":"первый","author":"claude-a","at":"`) {
		t.Errorf("JSON-форма истории: %s", js)
	}

	// Принципал без роли в проекте не видит и не пишет в его задачи; читатель видит, но не пишет.
	blind := WithPrincipal(ctx, &Principal{Name: "bob", Roles: map[string]string{}})
	if _, err := svc.History(blind, e.ID); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("история невидимой: %v", err)
	}
	viewer := WithPrincipal(ctx, &Principal{Name: "bob", Roles: map[string]string{"inf": "viewer"}})
	if _, err := svc.Add(viewer, open, "bob", "x"); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("читатель пишет: %v", err)
	}
	if _, err := svc.History(viewer, e.ID); err != nil {
		t.Errorf("читатель читает: %v", err)
	}
	if _, err := svc.PurgeHistory(viewer, e.ID); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("стирание не администратором: %v", err)
	}
	if _, err := svc.PurgeHistory(ctx, e.ID); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("стирание не из интерфейса: %v", err)
	}
	if n, err := svc.PurgeHistory(WithActor(ctx, Actor{Via: ViaUI}), e.ID); err != nil || n != 1 {
		t.Errorf("стирание: %d %v", n, err)
	}

	// Лента: слитая форма записи и задачи, итог только когда его просят и можно знать.
	_, err = svc.Add(ctx, hidden, "claude-a", "в другом проекте")
	store.Must(t, err)
	p, err := svc.Activity(ctx, ActivityQueryDTO{Kind: "comment", Limit: 10})
	if err != nil || len(p.Items) != 2 || p.Total != -1 || p.More {
		t.Fatalf("лента: %+v %v", p, err)
	}
	js, _ = json.Marshal(p.Items[0])
	for _, want := range []string{`"kind":"comment"`, `"task_id":`, `"task_title":"скрытая"`, `"project":"sec"`} {
		if !strings.Contains(string(js), want) {
			t.Errorf("лента: нет %s в %s", want, js)
		}
	}
	if strings.Contains(string(js), "EntryDTO") {
		t.Errorf("запись должна вливаться в элемент ленты: %s", js)
	}
	if p, err = svc.Activity(ctx, ActivityQueryDTO{Kind: "comment", Limit: 1, Page: true, WithTotal: true}); err != nil || p.Total != 2 || !p.More || len(p.Items) != 1 {
		t.Errorf("страница с итогом: %+v %v", p, err)
	}
	if p, err = svc.Activity(viewer, ActivityQueryDTO{Kind: "comment", Page: true, Limit: 10, WithTotal: true}); err != nil || len(p.Items) != 1 || p.Total != -1 {
		t.Errorf("читатель видит свой проект и итога не знает: %+v %v", p, err)
	}
	if _, err := svc.Activity(ctx, ActivityQueryDTO{Kind: "x"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("вид: %v", err)
	}
	if _, err := svc.Activity(viewer, ActivityQueryDTO{Project: "sec"}); !errors.Is(err, i18n.ErrNotFound) {
		t.Errorf("скрытый проект: %v", err)
	}

	if err := svc.Delete(ctx, e.ID, "claude-a"); err != nil {
		t.Errorf("удаление своего: %v", err)
	}
	if err := svc.Delete(ctx, e.ID, "claude-a"); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("повторное удаление: %v", err)
	}

	// Модель журнала в JSON мимо DTO не кодируется.
	if _, err := json.Marshal(issue.Entry{ID: 1}); err == nil {
		t.Error("issue.Entry закодировалась мимо DTO")
	}
}
