package web

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Уведомления и наблюдатели по REST и MCP: отметка прочитанным, подписка, отказы по каждому решению на en и ru
// и дамп таблиц — байт в байт.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run 'TestNotifyCorpus|TestNotifyRightsCorpus' (на SQLite и с -tags pg).

var notifyTables = []struct{ name, order string }{
	{"tasks", "id"},
	{"entries", "id"},
	{"notifications", "id"},
	{"watchers", "task_id, who"},
}

func TestNotifyCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h0, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	h := &adm{t: t, srv: httptest.NewServer(h0), st: st}
	t.Cleanup(func() { h.srv.Close(); st.Close() })

	t1 := h.task("infra", "Раз", nil)
	t2 := h.task("infra", "Два", nil)
	cm := func(id int64, text string) {
		t.Helper()
		call(t, h.srv, "POST", fmt.Sprintf("/api/tasks/%d/comments", id), map[string]any{"author": "claude-dev", "text": text}, 201)
	}
	cm(t1, "@claude-ba @owner посмотрите")
	cm(t1, "ещё раз @claude-ba")
	cm(t2, "@claude-ba и @claude-qa")
	cm(t2, "@owner")

	h.both("list ba", "GET", "/api/notifications?who=claude-ba", nil)
	h.both("list owner", "GET", "/api/notifications?who=owner", nil)
	h.both("list unread limit", "GET", "/api/notifications?who=claude-ba&unread=1&limit=2", nil)
	h.both("list nobody", "GET", "/api/notifications?who=claude-zz", nil)

	// Отметка прочитанным.
	rd := "/api/notifications/read"
	h.both("read no author", "POST", rd, map[string]any{"ids": []int64{1}})
	h.both("read blank author", "POST", rd, map[string]any{"author": "  ", "ids": []int64{1}})
	h.both("read nothing", "POST", rd, map[string]any{"author": "claude-ba"})
	many := make([]int64, 1001)
	for i := range many {
		many[i] = int64(i + 1)
	}
	h.both("read too many", "POST", rd, map[string]any{"author": "claude-ba", "ids": many})
	h.one("read foreign ids", "POST", rd, map[string]any{"author": "claude-zz", "ids": []int64{1, 2, 3, 4}})
	h.one("read some", "POST", rd, map[string]any{"author": "claude-ba", "ids": []int64{1, 999}})
	h.one("read again", "POST", rd, map[string]any{"author": "claude-ba", "ids": []int64{1}})
	h.one("read owner alias", "POST", rd, map[string]any{"author": "me", "all": true})
	h.one("read all", "POST", rd, map[string]any{"author": "claude-ba", "all": true})
	h.both("list ba after", "GET", "/api/notifications?who=claude-ba&unread=1", nil)

	// Подписка.
	wp := func(id int64) string { return fmt.Sprintf("/api/tasks/%d/watch", id) }
	h.both("watch no author", "POST", wp(t1), map[string]any{})
	h.both("watch service name", "POST", wp(t1), map[string]any{"author": "api"})
	h.both("watch service name ru", "POST", wp(t1), map[string]any{"author": "неизвестно"})
	h.both("watch long name", "POST", wp(t1), map[string]any{"author": strings.Repeat("я", 65)})
	h.both("watch unknown task", "POST", wp(999), map[string]any{"author": "claude-qa"})
	h.one("watch ok", "POST", wp(t1), map[string]any{"author": "claude-qa"})
	h.one("watch twice", "POST", wp(t1), map[string]any{"author": "claude-qa"})
	h.one("watch owner alias", "POST", wp(t1), map[string]any{"author": "owner"})
	h.one("watch long ok", "POST", wp(t2), map[string]any{"author": strings.Repeat("я", 64)})
	h.both("watchers", "GET", fmt.Sprintf("/api/tasks/%d/watchers", t1), nil)
	cm(t1, "комментарий для наблюдателей")
	h.both("list qa", "GET", "/api/notifications?who=claude-qa", nil)
	h.one("unwatch", "POST", wp(t1), map[string]any{"author": "claude-qa", "watch": false})
	h.one("unwatch absent", "POST", wp(t1), map[string]any{"author": "claude-qa", "watch": false})

	// MCP.
	h.mcpBoth("mcp inbox", "my_notifications", map[string]any{"author": "claude-ba", "all": true})
	h.mcpBoth("mcp inbox no author", "my_notifications", map[string]any{"author": ""})
	h.mcpOne("mcp inbox mark", "my_notifications", map[string]any{"author": "claude-qa", "mark_read": true})
	h.mcpBoth("mcp inbox after", "my_notifications", map[string]any{"author": "claude-qa", "all": true})
	h.mcpBoth("mcp watch no author", "watch_task", map[string]any{"author": "", "task": t2})
	h.mcpBoth("mcp watch service name", "watch_task", map[string]any{"author": "api", "task": t2})
	h.mcpBoth("mcp watch unknown", "watch_task", map[string]any{"author": "claude-qa", "task": 999})
	h.mcpOne("mcp watch ok", "watch_task", map[string]any{"author": "claude-qa", "task": t2})
	h.mcpOne("mcp unwatch", "watch_task", map[string]any{"author": "claude-qa", "task": t2, "watch": false})

	var dump strings.Builder
	for _, tb := range notifyTables {
		dump.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	res := h.out.String() + dump.String()
	noSecrets(t, res)
	compareAdminGolden(t, "notify", stableStamps(res))
}

// Права: участник видит и подписывается только на свои проекты, читатель не подписывается.
func TestNotifyRightsCorpus(t *testing.T) {
	srv, st := usersServer(t, "doska", "tracker")
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	fixOwnerStamp(t, st)
	ctx := t.Context()
	mk := func(project, title string) int64 {
		task, err := st.Create(ctx, store.NewTask{Title: title, Project: project, Author: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	d1, tr := mk("doska", "Доска раз"), mk("tracker", "Трекер раз")
	ua, _ := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: corpusPasswords[0]})
	ub, _ := st.CreateUser(ctx, store.UserInput{Username: "bob", Password: corpusPasswords[1]})
	st.SetMember(ctx, "doska", ua.ID, store.RoleEditor)
	st.SetMember(ctx, "doska", ub.ID, store.RoleViewer)
	alice := mustLogin(t, srv, "alice", corpusPasswords[0])
	bob := mustLogin(t, srv, "bob", corpusPasswords[1])
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	// Упоминание будит только тех, кто уже был на доске: alice и bob пишут по комментарию.
	for _, who := range []string{"alice", "bob"} {
		if _, err := st.Comment(ctx, d1, who, "привет"); err != nil {
			t.Fatal(err)
		}
	}
	// Упоминания рождают уведомления участникам и владельцу; задачи другого проекта — вне видимости alice.
	for _, c := range []struct {
		id   int64
		text string
	}{{d1, "@alice @bob @owner раз"}, {tr, "@alice @owner два"}, {d1, "@alice три"}} {
		if _, err := st.Comment(ctx, c.id, "test", c.text); err != nil {
			t.Fatal(err)
		}
	}

	var out strings.Builder
	do := func(name string, s *sess, method, path string, body any) {
		t.Helper()
		for _, lang := range []string{"en", "ru"} {
			fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
			code, raw := doLang(t, srv, s, lang, method, path, body)
			fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, code, raw)
		}
	}
	once := func(name string, s *sess, method, path string, body any) {
		t.Helper()
		fmt.Fprintf(&out, "## %s [en]\n", name)
		code, raw := doLang(t, srv, s, "en", method, path, body)
		fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, code, raw)
	}
	wp := func(id int64) string { return fmt.Sprintf("/api/tasks/%d/watch", id) }
	do("alice inbox", alice, "GET", "/api/notifications", nil)
	do("alice inbox asks for owner", alice, "GET", "/api/notifications?who=owner", nil)
	do("owner inbox", owner, "GET", "/api/notifications?who=owner", nil)
	do("alice watch no author", alice, "POST", wp(d1), map[string]any{})
	do("alice watch other project", alice, "POST", wp(tr), map[string]any{"author": "alice"})
	do("bob viewer watch", bob, "POST", wp(d1), map[string]any{"author": "bob"})
	once("alice watch", alice, "POST", wp(d1), map[string]any{"author": "alice"})
	do("alice watchers", alice, "GET", fmt.Sprintf("/api/tasks/%d/watchers", d1), nil)
	do("alice read nothing", alice, "POST", "/api/notifications/read", map[string]any{})
	do("alice read foreign", alice, "POST", "/api/notifications/read", map[string]any{"author": "owner", "all": true})
	once("alice read all", alice, "POST", "/api/notifications/read", map[string]any{"all": true})
	do("alice inbox after", alice, "GET", "/api/notifications", nil)
	do("owner inbox after", owner, "GET", "/api/notifications?who=owner", nil)
	for _, tb := range notifyTables[2:] {
		out.WriteString(dumpTable(t, st.DB, tb.name, tb.order))
	}
	noSecrets(t, out.String())
	compareAdminGolden(t, "notify_rights", stableStamps(out.String()))
}
