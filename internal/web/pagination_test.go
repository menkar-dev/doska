package web

import (
	"net/http"
	"time"

	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/menkar-dev/doska/internal/store"
	"net/url"
	"strings"
	"testing"
)

// pageResp — конверт коллекции v1.
type pageResp struct {
	Items      []map[string]any `json:"items"`
	NextCursor *string          `json:"next_cursor"`
	HasMore    bool             `json:"has_more"`
	Total      *int             `json:"total"`
}

func idOf(m map[string]any) string {
	for _, k := range []string{"id", "key", "jql", "who", "user_id"} {
		if v, ok := m[k]; ok {
			s := fmt.Sprint(v)
			if k == "user_id" {
				return s
			}
			if c, ok := m["category"]; ok && k == "key" {
				s += "|" + fmt.Sprint(c)
			}
			return s
		}
	}
	return fmt.Sprint(m)
}

// paginationFixture — доска с коллекциями больше страницы; возвращает сессию администратора.
func paginationFixture(t *testing.T) (*sess, map[string]string) {
	t.Helper()
	srv, st := usersServer(t, "infra")
	files, err := store.NewFiles(t.TempDir(), 1024, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Files = files
	adm := mustLogin(t, srv, "owner", "owner-password-1")
	pw := "pagination-password-1"
	for i := 0; i < 6; i++ {
		adm.want(t, "POST", "/api/v1/users", map[string]any{"username": fmt.Sprintf("u%d", i), "name": fmt.Sprintf("User %d", 5-i), "password": pw, "role": "member"}, 201)
	}
	for i := 0; i < 5; i++ {
		adm.want(t, "POST", "/api/v1/projects", map[string]any{"key": fmt.Sprintf("p%d", i), "author": "владелец"}, 201)
		adm.want(t, "POST", "/api/v1/labels", map[string]any{"key": fmt.Sprintf("l%d", i), "author": "владелец"}, 201)
		adm.want(t, "POST", "/api/v1/sprints", map[string]any{"name": fmt.Sprintf("S%d", 4-i), "author": "владелец"}, 201)
		adm.want(t, "POST", "/api/v1/projects/infra/versions", map[string]any{"name": fmt.Sprintf("v%d", i), "author": "владелец"}, 201)
		adm.want(t, "POST", "/api/v1/filters", map[string]any{"name": fmt.Sprintf("f%d", 4-i), "jql": "type = bug", "author": "владелец"}, 201)
		adm.want(t, "POST", "/api/v1/workflows", map[string]any{"name": fmt.Sprintf("w%d", i), "copy_from": 1, "author": "владелец"}, 201)
	}
	us, _ := st.Users(context.Background())
	for _, u := range us {
		if u.Username != "owner" {
			adm.want(t, "PUT", "/api/v1/projects/infra/members", map[string]any{"user_id": u.ID, "role": "editor"}, 200)
		}
	}
	var first map[string]any
	for i := 0; i < 8; i++ {
		var tk map[string]any
		json.Unmarshal(adm.want(t, "POST", "/api/v1/issues", map[string]any{"title": fmt.Sprintf("T%d", i), "project": "infra",
			"priority": i % 3, "estimate": []int{1, 2, 3, 5}[i%4], "due": fmt.Sprintf("2027-01-%02d", 20-i), "author": "владелец"}, 201), &tk)
		if first == nil {
			first = tk
		}
	}
	key := fmt.Sprint(first["key"])
	for i := 0; i < 6; i++ {
		who := fmt.Sprintf("claude-%d", i)
		if code, out := asAgent(t, srv, "POST", "/api/v1/issues/"+key+"/comments", map[string]any{"author": who, "text": "@владелец привет"}); code != 201 {
			t.Fatalf("комментарий: %d %s", code, out)
		}
		asAgent(t, srv, "POST", "/api/v1/issues/"+key+"/watch", map[string]any{"author": who, "watch": true})
		adm.want(t, "POST", "/api/v1/issues/"+key+"/worklog", map[string]any{"time": fmt.Sprintf("%dm", 10+i), "day": fmt.Sprintf("2026-12-%02d", 1+i%3), "author": "владелец"}, 201)
		rq, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/v1/issues/%s/attachments?author=claude-%d", srv.URL, key, i), strings.NewReader(strings.Repeat("x", 3+i)))
		rq.Header.Set("X-Filename", fmt.Sprintf("f%d.txt", 5-i))
		rq.Header.Set("Content-Type", "application/octet-stream")
		rq.Header.Set("Authorization", "Bearer "+usersToken)
		resp, err := http.DefaultClient.Do(rq)
		if err != nil || resp.StatusCode != 201 {
			t.Fatalf("загрузка: %v %v", err, resp)
		}
		resp.Body.Close()
	}
	return adm, map[string]string{"key": key}
}

// TestCollectionsPaginate — каждая коллекция v1: конверт, листание до конца в каждой
// сортировке без пропусков и дублей, подмена курсора и границы limit.
func TestCollectionsPaginate(t *testing.T) {
	adm, fx := paginationFixture(t)
	k := fx["key"]
	type col struct {
		name, path string
		sorts      []string
		total      bool
	}
	cols := []col{
		{"issues", "/api/v1/issues?include_archived=1", []string{"", "priority", "rank", "-updated", "updated", "-created", "created", "due", "-due", "-score", "score", "jql"}, true},
		{"issues jql", "/api/v1/issues?jql=" + url.QueryEscape("project = infra ORDER BY priority"), []string{"", "created", "-due"}, true},
		{"search", "/api/v1/search?jql=" + url.QueryEscape("project = infra"), []string{"", "priority", "-created", "due"}, true},
		{"projects", "/api/v1/projects?include_archived=1", []string{"", "-key", "name", "-name"}, true},
		{"sprints", "/api/v1/sprints", []string{"", "name", "-name", "start", "-start", "id"}, true},
		{"versions", "/api/v1/projects/infra/versions", []string{"", "name", "-name", "release", "-release", "id"}, true},
		{"labels", "/api/v1/labels", []string{"", "-key", "name", "-usage"}, true},
		{"filters", "/api/v1/filters", []string{"", "name", "-name", "-updated", "id"}, true},
		{"users", "/api/v1/users", []string{"", "-username", "name", "id"}, true},
		{"members", "/api/v1/projects/infra/members", []string{"", "-username", "role"}, true},
		{"notifications", "/api/v1/notifications", []string{"", "created"}, true},
		{"attachments", "/api/v1/issues/" + k + "/attachments", []string{"", "-created", "name", "-name", "size", "-size"}, true},
		{"worklog", "/api/v1/issues/" + k + "/worklog", []string{"", "created", "-created", "day", "-day"}, true},
		{"watchers", "/api/v1/issues/" + k + "/watchers", []string{"", "who", "-who", "since"}, true},
		{"comments", "/api/v1/issues/" + k + "/comments", []string{"", "created"}, true},
		{"events", "/api/v1/issues/" + k + "/events", []string{"", "created"}, true},
		{"activity", "/api/v1/activity", []string{"", "created"}, true},
		{"audit", "/api/v1/audit", []string{"", "created"}, true},
		{"workflows", "/api/v1/workflows", []string{"", "name", "-name", "id"}, true},
		{"statuses", "/api/v1/statuses", []string{"", "key", "-key"}, true},
		{"fields", "/api/v1/fields", []string{"", "key", "-key"}, true},
	}
	join := func(path, extra string) string {
		if strings.Contains(path, "?") {
			return path + "&" + extra
		}
		return path + "?" + extra
	}
	get := func(path string) pageResp {
		var p pageResp
		if err := json.Unmarshal(adm.want(t, "GET", path, nil, 200), &p); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return p
	}
	for _, c := range cols {
		t.Run(c.name, func(t *testing.T) {
			for _, sort := range c.sorts {
				base := c.path
				if sort != "" {
					base = join(base, "sort="+url.QueryEscape(sort))
				}
				whole := get(join(base, "limit=500"))
				if whole.HasMore || whole.NextCursor != nil || len(whole.Items) < 5 {
					t.Fatalf("sort=%q: целиком %d записей, has_more=%v", sort, len(whole.Items), whole.HasMore)
				}
				if whole.Total != nil && *whole.Total != len(whole.Items) {
					t.Fatalf("sort=%q: total %d, записей %d", sort, *whole.Total, len(whole.Items))
				}
				var got []string
				seen := map[string]bool{}
				cursor, pages := "", 0
				for {
					path := join(base, "limit=3")
					if cursor != "" {
						path = join(path, "cursor="+url.QueryEscape(cursor))
					}
					p := get(path)
					pages++
					if len(p.Items) > 3 || (p.HasMore && len(p.Items) != 3) || p.HasMore != (p.NextCursor != nil) {
						t.Fatalf("sort=%q страница %d: %d записей, has_more=%v, курсор %v", sort, pages, len(p.Items), p.HasMore, p.NextCursor)
					}
					for _, it := range p.Items {
						id := idOf(it)
						if seen[id] {
							t.Fatalf("sort=%q: дубль %s", sort, id)
						}
						seen[id] = true
						got = append(got, id)
					}
					if !p.HasMore {
						break
					}
					cursor = *p.NextCursor
					if pages > 200 {
						t.Fatal("листание не кончается")
					}
				}
				var want []string
				for _, it := range whole.Items {
					want = append(want, idOf(it))
				}
				if strings.Join(got, ",") != strings.Join(want, ",") || pages < 2 {
					t.Fatalf("sort=%q: по страницам %v, целиком %v, страниц %d", sort, got, want, pages)
				}
			}

			// Курсор с другим sort или фильтром, мусор и подмена тела — отказ.
			first := get(join(c.path, "limit=2"))
			if first.NextCursor == nil {
				t.Fatal("нет next_cursor")
			}
			cur := url.QueryEscape(*first.NextCursor)
			adm.want(t, "GET", join(c.path, "limit=2&cursor=!!!"), nil, 400)
			adm.want(t, "GET", join(c.path, "limit=2&cursor="+url.QueryEscape(base64.RawURLEncoding.EncodeToString([]byte(`{"k":[],"id":"1"}`)))), nil, 400)
			adm.want(t, "GET", join(c.path, "limit=2&cursor="+url.QueryEscape(base64.RawURLEncoding.EncodeToString([]byte(`{"k":["z"],"id":"1","s":"x","f":"y"}`)))), nil, 400)
			if c.name != "comments" && c.name != "events" { // у журнала фильтры — только author и role
				adm.want(t, "GET", join(c.path, "limit=2&extra_filter=1&cursor="+cur), nil, 400)
			}
			if len(c.sorts) > 2 {
				other := c.sorts[2]
				adm.want(t, "GET", join(c.path, "limit=2&sort="+url.QueryEscape(other)+"&cursor="+cur), nil, 400)
			}

			// Границы limit и посторонние параметры постраничности.
			for _, bad := range []string{"limit=0", "limit=501", "limit=-1", "limit=abc", "sort=nope"} {
				adm.want(t, "GET", join(c.path, bad), nil, 400)
			}
			get(join(c.path, "limit=1"))
			get(join(c.path, "limit=500"))
			for _, name := range []string{"before=1", "after=1", "offset=1", "page=1"} {
				var e struct{ Code string }
				json.Unmarshal(adm.want(t, "GET", join(c.path, name), nil, 400), &e)
				if e.Code != "err.read.unknown_param" {
					t.Fatalf("%s: код %q", name, e.Code)
				}
			}
			// Те же ответы у старого пути.
			if strings.HasPrefix(c.path, "/api/v1/") {
				old := "/api/" + strings.TrimPrefix(c.path, "/api/v1/")
				old = strings.Replace(old, "/api/issues", "/api/tasks", 1)
				var p pageResp
				json.Unmarshal(adm.want(t, "GET", join(old, "limit=2"), nil, 200), &p)
				if len(p.Items) != 2 || !p.HasMore {
					t.Fatalf("старый путь %s: %+v", old, p)
				}
			}
		})
	}
}

// Неизвестное значение перечислимого фильтра — 400 с ключом, а не пустой список.
func TestCollectionEnumFiltersRejectUnknown(t *testing.T) {
	adm, _ := paginationFixture(t)
	for _, p := range []string{
		"/api/v1/issues?type=xyz", "/api/v1/issues?category=xyz", "/api/v1/search?jql=project%3Dinfra&type=xyz",
		"/api/v1/activity?kind=xyz",
	} {
		var e struct{ Code string }
		json.Unmarshal(adm.want(t, "GET", p, nil, 400), &e)
		if !strings.HasPrefix(e.Code, "err.") {
			t.Errorf("%s: код %q", p, e.Code)
		}
	}
	adm.want(t, "GET", "/api/v1/issues?type=bug,task&category=active", nil, 200)
}

// Бэклог без sort — в порядке ранга; страницы сохраняют его.
func TestBacklogDefaultsToRankOrder(t *testing.T) {
	adm, _ := paginationFixture(t)
	ids := func(path string) []string {
		var p pageResp
		json.Unmarshal(adm.want(t, "GET", path, nil, 200), &p)
		var out []string
		for _, it := range p.Items {
			out = append(out, idOf(it))
		}
		return out
	}
	byRank := ids("/api/v1/issues?backlog=1&sort=rank&limit=500")
	byPrio := ids("/api/v1/issues?backlog=1&sort=priority&limit=500")
	if strings.Join(byRank, ",") == strings.Join(byPrio, ",") {
		t.Fatal("фикстура не различает ранг и приоритет")
	}
	if got := ids("/api/v1/issues?backlog=1&limit=500"); strings.Join(got, ",") != strings.Join(byRank, ",") {
		t.Fatalf("бэклог без sort: %v, по рангу %v", got, byRank)
	}
	var got []string
	cursor := ""
	for {
		var p pageResp
		path := "/api/v1/issues?backlog=1&limit=3"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		json.Unmarshal(adm.want(t, "GET", path, nil, 200), &p)
		for _, it := range p.Items {
			got = append(got, idOf(it))
		}
		if !p.HasMore {
			break
		}
		cursor = *p.NextCursor
	}
	if strings.Join(got, ",") != strings.Join(byRank, ",") {
		t.Fatalf("страницы бэклога: %v, по рангу %v", got, byRank)
	}
}

// Позиционный курсор переживает удаление записей между страницами: опора по id, а при её
// пропаже — пустая последняя страница, не ошибка.
func TestPositionalCursorSurvivesDeletes(t *testing.T) {
	adm, _ := paginationFixture(t)
	var p pageResp
	json.Unmarshal(adm.want(t, "GET", "/api/v1/sprints?limit=4", nil, 200), &p)
	if !p.HasMore || len(p.Items) != 4 {
		t.Fatalf("первая страница: %+v", p)
	}
	cur := url.QueryEscape(*p.NextCursor)
	for _, it := range p.Items[:3] {
		adm.want(t, "DELETE", fmt.Sprintf("/api/v1/sprints/%v", it["id"]), nil, 200)
	}
	var q pageResp
	json.Unmarshal(adm.want(t, "GET", "/api/v1/sprints?limit=4&cursor="+cur, nil, 200), &q)
	if len(q.Items) != 1 || q.HasMore {
		t.Fatalf("после удаления трёх: %+v", q)
	}
	adm.want(t, "DELETE", fmt.Sprintf("/api/v1/sprints/%v", p.Items[3]["id"]), nil, 200)
	json.Unmarshal(adm.want(t, "GET", "/api/v1/sprints?limit=4&cursor="+cur, nil, 200), &q)
	if q.HasMore {
		t.Fatalf("после удаления опоры: %+v", q)
	}
}
