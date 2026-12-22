package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Лента уведомлений по личному токену — только своя; общий токен и администратор читают как прежде. Имена выдуманные.

type feedPage struct {
	Items  []*service.NotificationDTO
	Unread int
}

func (p feedPage) text() string {
	var b strings.Builder
	for _, n := range p.Items {
		b.WriteString(n.Text + "\n")
	}
	return b.String()
}

// feedOf — непрочитанное по токену; query — «&who=…» или пусто.
func feedOf(t *testing.T, srv *httptest.Server, token, query string) feedPage {
	t.Helper()
	code, out := withToken(t, srv, token, "GET", "/api/v1/notifications?unread=1"+query, nil)
	var p feedPage
	if code != 200 || json.Unmarshal(out, &p) != nil {
		t.Fatalf("лента %q: %d %s", query, code, out)
	}
	return p
}

// wantFeed — в ленте ровно одна запись с текстом mark.
func wantFeed(t *testing.T, what string, p feedPage, mark string) {
	t.Helper()
	if len(p.Items) != 1 || p.Unread != 1 || !strings.Contains(p.text(), mark) {
		t.Errorf("%s: ждали одну запись %q, есть %d (unread %d): %s", what, mark, len(p.Items), p.Unread, p.text())
	}
}

func TestPersonalTokenReadsOwnFeed(t *testing.T) {
	srv, st := usersServer(t, "infra")
	ctx := context.Background()
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	ana, _ := agentWithRole(t, srv, admin, "bot-ana", "developer")
	agentWithRole(t, srv, admin, "bot-ben", "developer")
	people := map[string]string{}
	for _, u := range []store.UserInput{{Username: "erin", Password: "erins-password-1"}, {Username: "root2", Password: "roots-password-1", Role: "admin"}} {
		usr, err := st.CreateUser(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetMember(ctx, "infra", usr.ID, store.RoleEditor); err != nil {
			t.Fatal(err)
		}
		people[u.Username] = issueToken(t, mustLogin(t, srv, u.Username, u.Password), usr.ID).Token
	}
	id := store.Mk(t, st, "общая", func(n *store.NewTask) { n.Project = "infra"; n.Author = "bot-cy" })
	st.Comment(ctx, id, "bot-cy", "@"+store.Owner()+" note-owner")
	for _, who := range []string{"bot-ana", "bot-ben", "erin", "root2"} {
		st.Comment(ctx, id, "bot-cy", "@"+who+" note-"+who)
	}

	wantFeed(t, "агент без who", feedOf(t, srv, ana, ""), "note-bot-ana")
	wantFeed(t, "агент, своё имя", feedOf(t, srv, ana, "&who=bot-ana"), "note-bot-ana")
	wantFeed(t, "человек без who", feedOf(t, srv, people["erin"], ""), "note-erin")
	for name, token := range map[string]string{"агент": ana, "человек": people["erin"]} {
		for _, who := range []string{"bot-ben", "owner", "владелец"} {
			code, out := withToken(t, srv, token, "GET", "/api/v1/notifications?who="+who, nil)
			if code != 403 || !strings.Contains(string(out), "err.auth.token_feed") || strings.Contains(string(out), "note-") {
				t.Errorf("%s, чужая лента %s: %d %s", name, who, code, out)
			}
		}
	}
	// Страница и значок в шапке по токену агента — тоже его, а не владельца.
	code, out := withToken(t, srv, ana, "GET", "/inbox", nil)
	if code != 200 || strings.Contains(string(out), "note-owner") || !strings.Contains(string(out), "note-bot-ana") || !strings.Contains(string(out), `class="badge"`) {
		t.Errorf("страница входящих по токену агента: %d, владелец %v, своё %v", code, strings.Contains(string(out), "note-owner"), strings.Contains(string(out), "note-bot-ana"))
	}

	// Администратор и общий токен — как прежде.
	wantFeed(t, "администратор", feedOf(t, srv, people["root2"], ""), "note-root2")
	wantFeed(t, "администратор с чужим who", feedOf(t, srv, people["root2"], "&who=bot-ben"), "note-root2")
	wantFeed(t, "общий токен без who", feedOf(t, srv, usersToken, ""), "note-owner")
	wantFeed(t, "общий токен с who", feedOf(t, srv, usersToken, "&who=bot-ben"), "note-bot-ben")

	// Чужой номер по личному токену не отмечается, чужое имя — отказ.
	ben := feedOf(t, srv, usersToken, "&who=bot-ben").Items[0].ID
	if code, out := withToken(t, srv, ana, "POST", "/api/v1/notifications/read", map[string]any{"ids": []int64{ben}}); code != 200 || !strings.Contains(string(out), `"marked":0`) {
		t.Errorf("чужой номер: %d %s", code, out)
	}
	if code, _ := withToken(t, srv, ana, "POST", "/api/v1/notifications/read", map[string]any{"author": "bot-ben", "all": true}); code != 400 {
		t.Errorf("отметка за другого: %d", code)
	}
	if ok, out := mcpTool(t, srv, ana, "my_notifications", map[string]any{"author": "bot-ben"}); ok || strings.Contains(out, "note-") {
		t.Errorf("MCP, чужая лента: %v %s", ok, out)
	}
	if ok, out := mcpTool(t, srv, ana, "mark_notifications_read", map[string]any{"ids": []int64{ben}}); !ok || !strings.Contains(out, `"marked": 0`) || !strings.Contains(out, `"unread": 1`) {
		t.Errorf("MCP, чужой номер: %v %s", ok, out)
	}
	if ok, _ := mcpTool(t, srv, ana, "mark_notifications_read", map[string]any{"author": "bot-ben", "all": true}); ok {
		t.Error("MCP: отметка за другого прошла")
	}
	wantFeed(t, "чужая лента цела", feedOf(t, srv, usersToken, "&who=bot-ben"), "note-bot-ben")

	if ok, out := mcpTool(t, srv, ana, "my_notifications", map[string]any{"mark_read": true}); !ok || !strings.Contains(out, "note-bot-ana") || strings.Contains(out, "note-owner") || !strings.Contains(out, `"marked": 1`) {
		t.Errorf("MCP, своя лента: %v %s", ok, out)
	}
	if p := feedOf(t, srv, ana, ""); p.Unread != 0 {
		t.Errorf("своё прочитано, осталось %d", p.Unread)
	}
	// Общий токен отмечает за названного агента (так читает входящие пейсер).
	if code, out := asAgent(t, srv, "POST", "/api/v1/notifications/read", map[string]any{"author": "bot-ben", "ids": []int64{ben}}); code != 200 || !strings.Contains(string(out), `"marked":1`) {
		t.Errorf("общий токен, отметка: %d %s", code, out)
	}
}
