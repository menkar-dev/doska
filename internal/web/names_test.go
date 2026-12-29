package web

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func pageHas(t *testing.T, s *sess, path string, want ...string) string {
	t.Helper()
	body := string(s.want(t, "GET", path, nil, 200))
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("%s: no %q", path, w)
		}
	}
	return body
}

func TestPagesShowDisplayNames(t *testing.T) {
	srv, st := usersServer(t, "infra", "secret")
	ctx := context.Background()
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mia, miaSess := newUser(t, admin, "mia")
	leo, _ := newUser(t, admin, "leo")
	eve, _ := newUser(t, admin, "eve")
	setRole(t, admin, "infra", mia.ID, "developer")
	setRole(t, admin, "infra", leo.ID, "developer")
	setRole(t, admin, "secret", eve.ID, "developer")
	bot := newAgent(t, admin, "bot-docs")
	rename := func(id int64, name string) {
		admin.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", id), map[string]any{"name": name}, 200)
	}

	mk := func(title, who string) int64 {
		tk, err := st.Create(ctx, store.NewTask{Title: title, Project: "infra", Assignee: who, Author: "mia"})
		if err != nil {
			t.Fatal(err)
		}
		return tk.ID
	}
	forMia := mk("for-mia", "mia")
	mk("for-leo", "leo")
	mk("for-bot", "bot-docs")
	mk("for-new", "bot-unlisted")
	if _, err := st.Comment(ctx, forMia, "leo", "ping @mia"); err != nil {
		t.Fatal(err)
	}
	miaSess.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/comments", forMia), map[string]any{"text": "mine"}, 201)
	before := string(admin.want(t, "GET", "/api/v1/issues?project=infra", nil, 200))

	browse := fmt.Sprintf("/browse/INF-%d", forMia)
	rename(mia.ID, `Mia <b>Stone</b>`)
	rename(leo.ID, "Sam Lee")
	rename(bot.ID, "Sam Lee")
	rename(eve.ID, "Eve Foreign")

	const mias = "Mia &lt;b&gt;Stone&lt;/b&gt;"
	for _, p := range []string{"/?project=infra", "/backlog?project=infra", "/search?jql=project%3Dinfra", browse,
		"/activity", "/dashboard", "/inbox?all=1", "/status?project=infra"} {
		body := pageHas(t, admin, p)
		if strings.Contains(body, "<b>Stone</b>") {
			t.Errorf("%s: the name is not escaped", p)
		}
	}
	pageHas(t, admin, "/backlog?project=infra", mias, "Sam Lee", "(leo)", "(bot-docs)")
	pageHas(t, admin, "/dashboard?assignee=mia", mias, "for-mia")
	pageHas(t, admin, "/dashboard?assignee=Mia+%3Cb%3EStone%3C%2Fb%3E", "for-mia")
	pageHas(t, miaSess, "/dashboard", mias)
	pageHas(t, admin, browse, `data-also="leo"`, `data-author="mia"`, "Sam Lee (leo)",
		"Created by "+mias, `</span> `+mias+`</span>`)

	if after := string(admin.want(t, "GET", "/api/v1/issues?project=infra", nil, 200)); after != before {
		t.Errorf("REST changed by a rename:\n%s\n%s", before, after)
	}
	q := func(jql string) []string { return titles(t, admin.want(t, "GET", "/api/v1/search?jql="+jql, nil, 200)) }
	for _, jql := range []string{"assignee%20in%20agents", "assignee%20in%20agents%28%29"} {
		got := strings.Join(q(jql+"%20order%20by%20id"), ",")
		if got != "for-bot,for-new" {
			t.Errorf("%s: %s", jql, got)
		}
	}
	all := titles(t, admin.want(t, "GET", "/api/v1/issues?assignee=agents", nil, 200))
	slices.Sort(all)
	if got := strings.Join(all, ","); got != "for-bot,for-new" {
		t.Errorf("assignee=agents: %s", got)
	}

	// suggestions: by either name, keys inserted, nothing of a foreign project
	for _, p := range []string{"/api/v1/jql/suggest?q=assignee%20%3D%20sam", "/api/v1/command/suggest?q=for%20sam"} {
		body := string(miaSess.want(t, "GET", p, nil, 200))
		if !strings.Contains(body, `"leo`) || !strings.Contains(body, `"bot-docs`) {
			t.Errorf("%s: %s", p, body)
		}
	}
	for _, p := range []string{"/api/v1/jql/suggest?q=assignee%20%3D%20", "/api/v1/command/suggest?q=for%20", "/?project=infra", "/activity?author=Eve+Foreign", "/dashboard"} {
		body := string(miaSess.want(t, "GET", p, nil, 200))
		if strings.Contains(body, "Eve Foreign (") || strings.Contains(body, `"eve"`) || strings.Contains(body, `>eve<`) || strings.Contains(body, `value="eve"`) {
			t.Errorf("%s offers a foreign account", p)
		}
	}
	pageHas(t, admin, "/backlog?project=infra", `value="eve"`)

	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", leo.ID), map[string]any{"disabled": true}, 200)
	if body := pageHas(t, admin, "/backlog?project=infra", ">leo</span>"); strings.Contains(body, "(leo)") {
		t.Error("a disabled account keeps its name")
	}
}

func TestAgentDisplayName(t *testing.T) {
	srv, st := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mia, miaSess := newUser(t, admin, "mia")
	var bot, plain store.User
	decode := func(raw []byte, u *store.User) {
		if err := json.Unmarshal(raw, u); err != nil {
			t.Fatal(err)
		}
	}
	agent := func(body map[string]any, code int) []byte {
		body["kind"] = "agent"
		return admin.want(t, "POST", "/api/v1/users", body, code)
	}
	decode(agent(map[string]any{"name": "bot-docs", "display_name": " Docs Helper "}, 201), &bot)
	decode(agent(map[string]any{"name": "bot-plain", "display_name": ""}, 201), &plain)
	if bot.Author != "bot-docs" || bot.Name != "Docs Helper" || plain.Name != "bot-plain" {
		t.Fatalf("created: %+v %+v", bot, plain)
	}
	tk, err := st.Create(context.Background(), store.NewTask{Title: "for-bot", Project: "infra", Assignee: "bot-docs", Author: "bot-docs"})
	if err != nil {
		t.Fatal(err)
	}

	patch := func(id int64, name string, code int) []byte {
		return admin.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", id), map[string]any{"name": name}, code)
	}
	var got store.User
	decode(patch(bot.ID, "Writer", 200), &got)
	if got.Author != "bot-docs" || got.Username != bot.Username || got.Name != "Writer" {
		t.Fatalf("renamed: %+v", got)
	}
	pageHas(t, admin, fmt.Sprintf("/browse/INF-%d", tk.ID), "Writer", `data-author="bot-docs"`)
	if f := titles(t, admin.want(t, "GET", "/api/v1/search?jql=assignee%20%3D%20bot-docs", nil, 200)); len(f) != 1 {
		t.Errorf("filter by signature: %v", f)
	}
	pageHas(t, admin, "/settings/users", `<code>bot-docs</code> <span data-shown>Writer</span>`)

	for _, bad := range []string{strings.Repeat("я", 81), "a\nb", "a\x00b", "a\u202eb"} {
		patch(bot.ID, bad, 400)
		patch(mia.ID, bad, 400)
		agent(map[string]any{"name": "bot-bad", "display_name": bad}, 400)
	}
	patch(bot.ID, strings.Repeat("я", 80), 200)
	decode(patch(bot.ID, "  ", 200), &got)
	if got.Name != "bot-docs" || got.Author != "bot-docs" {
		t.Errorf("emptied agent: %+v", got)
	}
	decode(patch(mia.ID, "", 200), &got)
	if got.Name != "" || got.Author != "mia" {
		t.Errorf("emptied person: %+v", got)
	}
	admin.want(t, "POST", "/api/v1/users", map[string]any{"username": "leo", "password": "leo-password-1", "display_name": "Leo"}, 400)
	miaSess.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", bot.ID), map[string]any{"name": "x"}, 403)
}
