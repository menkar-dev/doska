package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Входящее и подписки на настоящей базе: сервис, репозиторий и сценарии вместе.
func TestNotificationServiceWithStore(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	ctx := t.Context()
	svc := New(st)
	id := store.Mk(t, st, "задача")
	_, err = svc.Comments().Add(ctx, id, "claude-a", "@владелец взгляни")
	store.Must(t, err)

	p, err := svc.Notifications().List(ctx, NotifyFilterDTO{Who: store.Owner(), UnreadOnly: true})
	store.Must(t, err)
	if p.Unread != 1 || len(p.Items) != 1 || p.Total != -1 {
		t.Fatalf("входящее владельца: %+v", p)
	}
	js, _ := json.Marshal(p.Items[0])
	if !strings.HasPrefix(string(js), `{"id":`) || !strings.Contains(string(js), `"kind":"mention","task_id":`) ||
		!strings.Contains(string(js), `"entry_kind":"comment","author":"claude-a","text":"@владелец взгляни","at":"`) || !strings.HasSuffix(string(js), `"read":false}`) {
		t.Errorf("JSON-форма уведомления: %s", js)
	}

	ws, err := svc.Notifications().Watch(ctx, id, "claude-b", true)
	store.Must(t, err)
	if js, _ = json.Marshal(ws); !strings.Contains(string(js), `"who":"claude-b","since":"`) {
		t.Errorf("JSON-форма подписчика: %s", js)
	}
	if n, err := svc.Notifications().MarkRead(ctx, store.Owner(), nil, true); err != nil || n != 1 {
		t.Errorf("отметка: %d %v", n, err)
	}
	if u, err := svc.Notifications().Unread(ctx, store.Owner()); err != nil || u != 0 {
		t.Errorf("непрочитанных: %d %v", u, err)
	}
}
