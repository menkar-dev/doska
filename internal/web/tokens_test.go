package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Личные токены и справочник: подпись из токена в REST и MCP, отказы, отзыв, учёт общего токена, секрет не
// утекает в ответы, журнал настроек и лог. Имена и пароли выдуманные.

func withToken(t *testing.T, srv *httptest.Server, token, method, path string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func userByAuthor(t *testing.T, admin *sess, author string) *service.UserDTO {
	t.Helper()
	var page struct{ Items []*service.UserDTO }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/users?limit=200", nil, 200), &page)
	for _, u := range page.Items {
		if u.Author == author {
			return u
		}
	}
	t.Fatalf("в справочнике нет %q", author)
	return nil
}

func issueToken(t *testing.T, s *sess, userID int64) service.IssuedTokenDTO {
	t.Helper()
	var it service.IssuedTokenDTO
	json.Unmarshal(s.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/tokens", userID), map[string]any{"name": "ci"}, 201), &it)
	if !strings.HasPrefix(it.Token, "dsk_"+it.Prefix+"_") {
		t.Fatalf("выдан не токен: %+v", it)
	}
	return it
}

func taskAuthors(t *testing.T, st *store.Store, id int64) map[string]bool {
	t.Helper()
	d, err := st.Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, e := range d.Log {
		out[e.Author] = true
	}
	return out
}

func TestPersonalTokenSignsWrites(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	srv, st := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")

	// Новое имя по общему токену заводит агента в справочнике.
	if code, out := asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "shared", "project": "infra", "author": "bot-zeta"}); code != 201 {
		t.Fatalf("общий токен: %d %s", code, out)
	}
	zeta := userByAuthor(t, admin, "bot-zeta")
	if zeta.Kind != service.KindAgent {
		t.Fatalf("вид агента: %+v", zeta)
	}
	it := issueToken(t, admin, zeta.ID)

	var task service.TaskDTO
	code, out := withToken(t, srv, it.Token, "POST", "/api/tasks", map[string]any{"title": "personal", "project": "infra"})
	if code != 201 || json.Unmarshal(out, &task) != nil {
		t.Fatalf("личный токен без author: %d %s", code, out)
	}
	if a := taskAuthors(t, st, task.ID); !a["bot-zeta"] || len(a) != 1 {
		t.Fatalf("подпись записи: %v", a)
	}
	if code, out := withToken(t, srv, it.Token, "POST", "/api/tasks", map[string]any{"title": "same", "project": "infra", "author": "bot-zeta"}); code != 201 {
		t.Fatalf("тот же author: %d %s", code, out)
	}
	if code, _ := withToken(t, srv, it.Token, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra", "author": "bot-other"}); code != 400 {
		t.Fatalf("чужой author в теле: %d", code)
	}
	if code, out := withToken(t, srv, it.Token, "POST", "/api/tasks?author=bot-other", map[string]any{"title": "x", "project": "infra"}); code != 403 ||
		!strings.Contains(string(out), "err.auth.token_author") {
		t.Fatalf("чужой ?author=: %d %s", code, out)
	}

	// MCP: подпись из токена, чужое имя — отказ инструмента.
	call := func(args map[string]any) (int, []byte) {
		return withToken(t, srv, it.Token, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "add_comment", "arguments": args}})
	}
	if code, out := call(map[string]any{"id": task.ID, "text": "из MCP"}); code != 200 || strings.Contains(string(out), `"isError":true`) {
		t.Fatalf("MCP без author: %d %s", code, out)
	}
	if code, out := call(map[string]any{"id": task.ID, "text": "чужое", "author": "bot-other"}); code != 403 || !strings.Contains(string(out), "err.auth.token_author") {
		t.Fatalf("MCP с чужим author: %d %s", code, out)
	}
	d, _ := st.Detail(context.Background(), task.ID)
	if last := d.Log[len(d.Log)-1]; last.Author != "bot-zeta" || !strings.Contains(last.Text, "из MCP") {
		t.Fatalf("комментарий MCP: %+v", last)
	}

	// Заголовок подписи от клиента стирается: общий токен им не подпишется чужим именем.
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "add_comment", "arguments": map[string]any{"id": task.ID, "text": "подлог"}}})
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+usersToken)
	req.Header.Set("X-Doska-Signed-As", "bot-zeta")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	spoof, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(spoof), `"isError":true`) {
		t.Fatalf("подпись заголовком по общему токену: %s", spoof)
	}

	// Токены выдаются и отзываются только из интерфейса; владельцу не выдаются.
	if code, _ := asAgent(t, srv, "POST", fmt.Sprintf("/api/v1/users/%d/tokens", zeta.ID), map[string]any{"name": "x"}); code != 403 {
		t.Fatalf("выдача по общему токену: %d", code)
	}
	if code, _ := withToken(t, srv, it.Token, "GET", fmt.Sprintf("/api/v1/users/%d/tokens", zeta.ID), nil); code != 403 {
		t.Fatalf("список по личному токену: %d", code)
	}
	admin.want(t, "POST", "/api/v1/users/1/tokens", map[string]any{"name": "x"}, 403)

	// Секрет — только в ответе на выдачу.
	list := admin.want(t, "GET", fmt.Sprintf("/api/v1/users/%d/tokens", zeta.ID), nil, 200)
	secret := it.Token[len("dsk_"+it.Prefix+"_"):]
	if !strings.Contains(string(list), it.Prefix) || strings.Contains(string(list), secret) {
		t.Fatalf("список токенов: %s", list)
	}
	var leaks int
	st.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM audit WHERE text LIKE '%'||?||'%' OR COALESCE(args, '') LIKE '%'||?||'%')
		+ (SELECT COUNT(*) FROM api_tokens WHERE hash LIKE '%'||?||'%')`, secret, secret, secret).Scan(&leaks)
	if leaks != 0 || strings.Contains(logs.String(), secret) {
		t.Fatalf("секрет утёк: строк %d, в логе %v", leaks, strings.Contains(logs.String(), secret))
	}

	// Отзыв, неизвестный токен, отключённый пользователь — 401.
	admin.want(t, "DELETE", fmt.Sprintf("/api/v1/users/%d/tokens/%d", zeta.ID, it.ID), nil, 200)
	if code, _ := withToken(t, srv, it.Token, "GET", "/api/tasks", nil); code != 401 {
		t.Fatalf("отозванный: %d", code)
	}
	if code, _ := withToken(t, srv, "dsk_000000000000_"+strings.Repeat("0", 64), "GET", "/api/tasks", nil); code != 401 {
		t.Fatalf("неизвестный: %d", code)
	}
	second := issueToken(t, admin, zeta.ID)
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", zeta.ID), map[string]any{"disabled": true}, 200)
	if code, _ := withToken(t, srv, second.Token, "GET", "/api/tasks", nil); code != 401 {
		t.Fatalf("отключённый: %d", code)
	}

	// Чтения, фильтры и неудавшиеся записи не заводят агентов и не считаются.
	asAgent(t, srv, "GET", "/api/tasks?author=ghost-read", nil)
	if code, _ := asAgent(t, srv, "POST", "/api/tasks", map[string]any{"project": "infra", "author": "ghost-fail"}); code < 400 {
		t.Fatalf("запись без заголовка прошла: %d", code)
	}
	asAgent(t, srv, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "project_activity", "arguments": map[string]any{"author": "ghost-filter"}}})
	var ghosts int
	st.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE author LIKE 'ghost-%'`).Scan(&ghosts)
	if ghosts != 0 {
		t.Fatalf("агенты-фантомы: %d", ghosts)
	}

	// Общий токен работает как раньше и учитывается по автору; учёт видит только администратор в интерфейсе.
	if code, _ := asAgent(t, srv, "GET", "/api/v1/admin/legacy-usage", nil); code != 403 {
		t.Fatalf("учёт по токену: %d", code)
	}
	var usage struct{ Items []service.LegacyUseDTO }
	out = admin.want(t, "GET", "/api/v1/admin/legacy-usage", nil, 200)
	if json.Unmarshal(out, &usage) != nil {
		t.Fatalf("учёт общего токена: %s", out)
	}
	found := false
	for _, u := range usage.Items {
		found = found || (u.Author == "bot-zeta" && u.Requests >= 1 && u.LastSeen != "")
		if strings.HasPrefix(u.Author, "ghost-") || u.Author == "" {
			t.Errorf("учтено не-запись: %+v", u)
		}
	}
	if !found {
		t.Fatalf("учёт без bot-zeta: %s", out)
	}
}

func TestHumanTokenForHimself(t *testing.T) {
	srv, st := usersServer(t, "infra", "web")
	ctx := context.Background()
	erin, err := st.CreateUser(ctx, store.UserInput{Username: "erin", Password: "erins-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetMember(ctx, "infra", erin.ID, store.RoleEditor); err != nil {
		t.Fatal(err)
	}
	s := mustLogin(t, srv, "erin", "erins-password-1")
	it := issueToken(t, s, erin.ID)
	s.want(t, "POST", "/api/v1/users/1/tokens", map[string]any{"name": "x"}, 403)

	var task service.TaskDTO
	code, out := withToken(t, srv, it.Token, "POST", "/api/tasks", map[string]any{"title": "by erin", "project": "infra"})
	if code != 201 || json.Unmarshal(out, &task) != nil {
		t.Fatalf("запись человека по токену: %d %s", code, out)
	}
	if a := taskAuthors(t, st, task.ID); !a["erin"] {
		t.Fatalf("подпись: %v", a)
	}
	// MCP — только агентам: принципал человека до инструментов не доходит.
	if code, _ := withToken(t, srv, it.Token, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); code != 403 {
		t.Fatalf("человек на /mcp: %d", code)
	}
	// Видимость человека — его проекты, как в интерфейсе.
	if code, _ := withToken(t, srv, it.Token, "POST", "/api/tasks", map[string]any{"title": "x", "project": "web"}); code != 404 {
		t.Fatalf("чужой проект по токену: %d", code)
	}
}

func mcpRaw(t *testing.T, srv *httptest.Server, token string, hdr map[string]string, body any) (int, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func comment(id int64, author string) map[string]any {
	args := map[string]any{"id": id, "text": "x"}
	if author != "" {
		args["author"] = author
	}
	return map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "add_comment", "arguments": args}}
}

// MCP по общему токену: справочник и учёт — только после удавшейся записи; служебные заголовки клиента стираются;
// пакет вызовов по личному токену с чужим author — 403.
func TestMCPSharedAccountingAndHeaders(t *testing.T) {
	srv, st := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	id := store.Mk(t, st, "x", func(n *store.NewTask) { n.Project = "infra" })

	if _, out := mcpRaw(t, srv, usersToken, nil, comment(999999, "ghost-mcp")); !strings.Contains(out, `"isError":true`) {
		t.Fatalf("запись в несуществующую задачу: %s", out)
	}
	if _, out := mcpRaw(t, srv, usersToken, nil, comment(id, "bot-kappa")); strings.Contains(out, `"isError":true`) {
		t.Fatalf("запись по общему токену: %s", out)
	}
	var ghosts int
	st.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE author = 'ghost-mcp'`).Scan(&ghosts)
	if ghosts != 0 {
		t.Fatal("неудавшийся вызов MCP завёл агента")
	}
	kappa := userByAuthor(t, admin, "bot-kappa")

	// Присланные клиентом признаки личного токена и имя подписи стираются: общий токен пишет своим author.
	spoof := map[string]string{"X-Doska-Personal": "1", "X-Doska-Signed-As": "bot-zeta", "X-Doska-Shared": ""}
	if _, out := mcpRaw(t, srv, usersToken, spoof, comment(id, "bot-kappa")); strings.Contains(out, `"isError":true`) {
		t.Fatalf("заголовки клиента не стёрты: %s", out)
	}
	d, _ := st.Detail(context.Background(), id)
	if last := d.Log[len(d.Log)-1]; last.Author != "bot-kappa" {
		t.Fatalf("подпись после подлога заголовками: %+v", last)
	}

	it := issueToken(t, admin, kappa.ID)
	batch := []any{comment(id, ""), comment(id, "bot-other")}
	if code, out := mcpRaw(t, srv, it.Token, nil, batch); code != 403 || !strings.Contains(out, "err.auth.token_author") {
		t.Fatalf("пакет с чужим author по личному токену: %d %s", code, out)
	}
}
