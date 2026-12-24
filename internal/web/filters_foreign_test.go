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

// Чужой фильтр участнику виден только со значениями, за которыми не может стоять невидимое; занятое скрытым
// фильтром имя отвечает одинаково, без имени, номера и автора.

func filterNames(t *testing.T, b []byte) []string {
	t.Helper()
	var page struct{ Items []struct{ Name string } }
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatalf("фильтры: %v %s", err, b)
	}
	out := []string{}
	for _, f := range page.Items {
		out = append(out, f.Name)
	}
	slices.Sort(out)
	return out
}

func filterID(t *testing.T, s *sess, name string) int64 {
	t.Helper()
	var f struct{ ID int64 }
	if err := json.Unmarshal(s.want(t, "GET", "/api/v1/filters/"+name, nil, 200), &f); err != nil {
		t.Fatal(err)
	}
	return f.ID
}

func TestForeignFilterWithUncheckableValuesIsHidden(t *testing.T) {
	w := zqSeed(t, true)
	// метка и спринт, за которыми только задачи чужого проекта
	for _, c := range [][2]string{
		{"/api/v1/labels", `{"key":"zq-label"}`},
		{"/api/v1/sprints", `{"name":"zq-sprint"}`}, {"/api/v1/sprints", `{"name":"Later"}`},
		{"/api/v1/issues", `{"project":"zqhid","title":"zq-in-sprint","tags":["zq-label"],"sprint":"zq-sprint"}`},
	} {
		if code, b := w.admin.do(t, "POST", c[0], json.RawMessage(c[1])); code/100 != 2 {
			t.Fatalf("%s %s: %d %s", c[0], c[1], code, b)
		}
	}
	// имена меток и спринтов общие и отдаются участнику списками: фильтр с ними ничего не добавляет.
	// Сузят списки — сузить и проверку чужих фильтров.
	for path, name := range map[string]string{"/api/v1/labels": `"zq-label"`, "/api/v1/sprints": `"zq-sprint"`} {
		if b := w.member.want(t, "GET", path, nil, 200); !strings.Contains(string(b), name) {
			t.Errorf("%s участнику без %s: %s", path, name, b)
		}
	}
	var sprints struct {
		Items []struct {
			ID   int64
			Name string
		}
	}
	if err := json.Unmarshal(w.admin.want(t, "GET", "/api/v1/sprints", nil, 200), &sprints); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, s := range sprints.Items {
		ids[s.Name] = s.ID
	}
	hidden := map[string]string{
		"f-ver-name":   `fixVersion = zqver`,
		"f-ver-id":     `fixVersion = 2`,
		"f-ver-list":   `project = infra AND fixVersion in (v1, zqver)`,
		"f-ver-not":    `fixVersion != "zqver"`,
		"f-ver-nope":   `fixVersion = nothing`,
		"f-ver-nope-n": `fixVersion = 999`,
		"f-text":       `text ~ zqsecret`,
		"f-title":      `title ~ zqsecret OR type = bug`,
		"f-desc":       `description !~ zqsecret`,
		"f-who":        `assignee = zqghost`,
		"f-neg":        `NOT project = infra AND text ~ zqsecret`,
		"f-neq":        `project != infra AND assignee = bob`,
		"f-key":        `key = ZQH-2`,
		"f-key-nope":   `key = ZQH-999`,
		"f-parent":     `parent = ZQH-1`,
	}
	visible := map[string]string{
		"s-ver":    `fixVersion = v1`,
		"s-verid":  `fixVersion = 1`,
		"s-verfn":  `fixVersion in releasedVersions()`,
		"s-text":   `project = infra AND text ~ comment`,
		"s-who":    `project in (infra) AND assignee = bob`,
		"s-me":     `assignee = currentUser()`,
		"s-empty":  `assignee is EMPTY`,
		"s-key":    `key = INF-2`,
		"s-plain":  `priority = P2`,
		"s-label":  `label = common`,
		"s-nope":   `label = nothing`,
		"s-sprint": `sprint = Shared`,
		"s-later":  fmt.Sprintf(`sprint in (Later, %d)`, ids["Shared"]),
		"s-open":   `sprint in openSprints()`,
		"s-par":    `parent = INF-1`,
		"s-or":     `project = infra OR text ~ comment`,
	}
	for _, m := range []map[string]string{hidden, visible} {
		for name, jql := range m {
			w.admin.want(t, "POST", "/api/v1/filters", map[string]any{"name": name, "jql": jql}, 201)
		}
	}
	want := []string{"mixed"}
	for name := range visible {
		want = append(want, name)
	}
	slices.Sort(want)

	for who, get := range w.readers {
		_, b := get("/api/v1/filters?limit=200")
		if got := filterNames(t, b); !slices.Equal(got, want) {
			t.Errorf("%s: список %v, ждали %v", who, got, want)
		}
		_, b = get("/api/v1/filters?counts=1&limit=200")
		if strings.Contains(string(b), "f-") {
			t.Errorf("%s: счётчики называют скрытый: %s", who, zqCut(b))
		}
		missCode, miss := get("/api/v1/filters/nothing-here")
		for name := range hidden {
			id := filterID(t, w.admin, name)
			for _, path := range []string{"/api/v1/filters/" + name, fmt.Sprintf("/api/v1/filters/%d", id),
				"/api/v1/search?filter=" + name} {
				code, b := get(path)
				if code != missCode || strings.Contains(strings.ReplaceAll(string(b), name, ""), "f-") {
					t.Errorf("%s: %s -> %d %s", who, path, code, zqCut(b))
				}
			}
			_, b := get("/api/v1/filters/" + name)
			if got := strings.ReplaceAll(string(b), name, "nothing-here"); got != string(miss) {
				t.Errorf("%s: %s отличается от несуществующего:\n%s\n%s", who, name, got, miss)
			}
		}
	}
	for _, p := range []string{"/search", "/search?filter=f-text", "/dashboard", "/"} {
		if _, b := w.member.do(t, "GET", p, nil); strings.Contains(strings.ReplaceAll(string(b), "filter=f-text", ""), "f-ver") {
			t.Errorf("страница %s называет скрытый фильтр", p)
		}
	}

	// Свои фильтры автор видит с любыми значениями; другой участник их не видит.
	for name, jql := range map[string]string{"own-ver": `fixVersion = nothing`, "own-text": `text ~ zqsecret`} {
		w.member.want(t, "POST", "/api/v1/filters", map[string]any{"name": name, "jql": jql}, 201)
		w.member.want(t, "GET", "/api/v1/filters/"+name, nil, 200)
		if code, b := w.carol.do(t, "GET", "/api/v1/filters/"+name, nil); code != 404 {
			t.Errorf("чужому участнику виден %s: %d %s", name, code, b)
		}
	}
	if ok, text := mcpTool(t, w.srv, w.bot, "save_filter", map[string]any{"name": "bot-own", "jql": "text ~ zqsecret"}); !ok {
		t.Fatalf("агент сохраняет свой: %s", text)
	}
	if ok, text := mcpTool(t, w.srv, w.bot, "list_filters", map[string]any{}); !ok || !strings.Contains(text, "bot-own") ||
		strings.Contains(text, "f-ver") || strings.Contains(text, "own-text") {
		t.Errorf("list_filters агента: %v %s", ok, zqCut([]byte(text)))
	}
}

func TestHiddenFilterNameConflictIsNeutral(t *testing.T) {
	w := zqSeed(t, true)
	w.admin.want(t, "POST", "/api/v1/filters", map[string]any{"name": "shown", "jql": "priority = P2"}, 201)
	w.admin.want(t, "POST", "/api/v1/filters", map[string]any{"name": "secret-f", "jql": "text ~ zqsecret"}, 201)
	w.member.want(t, "POST", "/api/v1/filters", map[string]any{"name": "mine", "jql": "type = bug"}, 201)
	mine := fmt.Sprintf("/api/v1/filters/%d", filterID(t, w.member, "mine"))
	before := w.admin.want(t, "GET", "/api/v1/filters?limit=200", nil, 200)

	var neutral string
	for _, name := range []string{"Secret-F", "ZQ-Filter", "zq-status"} {
		for _, r := range []struct{ method, path string }{{"POST", "/api/v1/filters"}, {"PATCH", mine}} {
			body := map[string]any{"name": name}
			if r.method == "POST" {
				body["jql"] = "type = bug"
			}
			code, b := w.member.do(t, r.method, r.path, body)
			if neutral == "" {
				neutral = string(b)
			}
			if code != 409 || string(b) != neutral || strings.Contains(strings.ToLower(string(b)), strings.ToLower(name)) ||
				strings.Contains(string(b), "#") || strings.Contains(string(b), "владелец") {
				t.Errorf("%s %s %q: %d %s", r.method, r.path, name, code, b)
			}
		}
		if ok, text := mcpTool(t, w.srv, w.bot, "save_filter", map[string]any{"name": name, "jql": "type = bug"}); ok ||
			strings.Contains(strings.ToLower(text), strings.ToLower(name)) || strings.Contains(text, "#") {
			t.Errorf("save_filter %q: %v %s", name, ok, text)
		}
	}
	if got := w.admin.want(t, "GET", "/api/v1/filters?limit=200", nil, 200); string(got) != string(before) {
		t.Errorf("фильтры изменились:\n%s\n%s", before, got)
	}
	// видимый чужой: конфликт называет имя и номер, правка — автора
	code, b := w.member.do(t, "POST", "/api/v1/filters", map[string]any{"name": "Shown", "jql": "type = bug"})
	if code != 409 || !strings.Contains(string(b), "shown") || !strings.Contains(string(b), "#") {
		t.Errorf("конфликт с видимым: %d %s", code, b)
	}
	code, b = w.member.do(t, "PATCH", mine, map[string]any{"name": "shown"})
	if code != 409 || !strings.Contains(string(b), "shown") {
		t.Errorf("переименование в видимый: %d %s", code, b)
	}
	if code, b = w.member.do(t, "DELETE", fmt.Sprintf("/api/v1/filters/%d", filterID(t, w.member, "shown")), nil); code != 403 {
		t.Errorf("удаление видимого чужого: %d %s", code, b)
	}
	// скрытый: PATCH и DELETE — как несуществующий номер, по имени и по номеру в MCP тоже
	id := filterID(t, w.admin, "secret-f")
	for _, method := range []string{"PATCH", "DELETE"} {
		var body any
		if method == "PATCH" {
			body = map[string]any{"name": "x"}
		}
		gc, got := w.member.do(t, method, fmt.Sprintf("/api/v1/filters/%d", id), body)
		wc, want := w.member.do(t, method, "/api/v1/filters/999", body)
		if gc != 404 || wc != 404 || strings.ReplaceAll(string(got), fmt.Sprint(id), "999") != string(want) {
			t.Errorf("%s скрытого: %d %s; несуществующего: %d %s", method, gc, got, wc, want)
		}
	}
	for _, ref := range []string{"secret-f", fmt.Sprint(id)} {
		ok, text := mcpTool(t, w.srv, w.bot, "delete_filter", map[string]any{"filter": ref})
		if ok || strings.Contains(strings.ReplaceAll(text, ref, ""), "secret") {
			t.Errorf("delete_filter %q: %v %s", ref, ok, text)
		}
	}
	w.admin.want(t, "GET", "/api/v1/filters/secret-f", nil, 200)
}

// Свой фильтр, запрос которого стал невидим после потери доступа, — 404; администратор его видит и правит.
func TestOwnFilterAfterLostAccess(t *testing.T) {
	w := zqSeed(t, true)
	ctx := context.Background()
	users, err := w.st.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var alice int64
	for _, u := range users {
		if u.Username == "alice" {
			alice = u.ID
		}
	}
	if err := w.st.SetMember(ctx, "zqhid", alice, store.RoleEditor); err != nil {
		t.Fatal(err)
	}
	w.member.want(t, "POST", "/api/v1/filters", map[string]any{"name": "lost", "jql": "project = zqhid"}, 201)
	p := fmt.Sprintf("/api/v1/filters/%d", filterID(t, w.member, "lost"))
	if err := w.st.SetMember(ctx, "zqhid", alice, ""); err != nil {
		t.Fatal(err)
	}
	w.member.want(t, "GET", p, nil, 404)
	w.member.want(t, "PATCH", p, map[string]any{"name": "x"}, 404)
	w.member.want(t, "DELETE", p, nil, 404)
	w.admin.want(t, "GET", p, nil, 200)
	w.admin.want(t, "PATCH", p, map[string]any{"name": "lost2"}, 200)
}
