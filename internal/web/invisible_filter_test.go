package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// DOSKA-245: что участник без доступа к проекту узнаёт о нём из JQL, фильтров и списка задач. Мир с чужим проектом
// против мира без него, данные — zqSeed.

// zqLabelTwin — второй чужой проект: подпись его статуса та же, что у in_progress, а ключ свой.
func zqLabelTwin(t *testing.T, w zqWorld) {
	t.Helper()
	var wf struct{ ID int64 }
	b := w.admin.want(t, "POST", "/api/v1/workflows", map[string]any{"name": "zq-twin", "statuses": []map[string]any{
		{"key": "zqnew", "label": "zq-new", "category": "backlog"}, {"key": "zqwork", "label": "In Progress", "category": "active"},
		{"key": "zqend", "label": "zq-end", "category": "done"}}}, 201)
	if json.Unmarshal(b, &wf) != nil || wf.ID == 0 {
		t.Fatalf("процесс: %s", b)
	}
	w.admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "zqtwin", "prefix": "ZQT", "name": "zq-twin", "workflow_id": wf.ID}, 201)
}

func zqStatusID(t *testing.T, w zqWorld, key string) int64 {
	t.Helper()
	b := w.admin.want(t, "GET", "/api/v1/workflows", nil, 200)
	var r struct {
		Items []struct {
			Statuses []struct {
				ID  int64
				Key string
			}
		}
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	for _, wf := range r.Items {
		for _, s := range wf.Statuses {
			if s.Key == key {
				return s.ID
			}
		}
	}
	t.Fatalf("нет статуса %s: %s", key, zqCut(b))
	return 0
}

// То, о чём карточка: подсказки отказа и ссылки «PREFIX-N» чужого не называют (закрыто в DOSKA-207).
func TestJQLHintsNameOnlyVisibleDOSKA245(t *testing.T) {
	w := zqSeed(t, true)
	for _, jql := range []string{"project+%3D+nope", "status+%3D+nope", "status+%3D+%22no+such%22"} {
		p := "/api/v1/search?jql=" + jql
		if code, b := w.admin.do(t, "GET", p, nil); code != 400 || !strings.Contains(string(b), zqMark) {
			t.Errorf("%s: администратору подсказка полная: %d %s", p, code, b)
		}
		for who, get := range w.readers {
			if code, b := get(p); code != 400 || strings.Contains(string(b), zqMark) {
				t.Errorf("%s, %s: %d %s", p, who, code, b)
			}
		}
	}
	w.member.want(t, "PATCH", "/api/v1/issues/INF-2", map[string]any{"description": "see ZQH-2 and INF-3"}, 200)
	if _, b := w.member.do(t, "GET", "/browse/INF-2", nil); strings.Contains(string(b), "/browse/ZQH-2") || !strings.Contains(string(b), "/browse/INF-3") {
		t.Error("ссылки в описании: ZQH-2 не должна быть ссылкой, INF-3 — должна")
	}
}

// Фильтр держит номера статусов на день сохранения: участнику проекта с более поздним процессом он виден и считает
// задачи статуса с тем же ключом, хотя сам номер ему чужой. Чужой номер, набранный руками, этого не даёт.
func TestFilterCoversVisibleWorkflowWithSameKeyDOSKA245(t *testing.T) {
	srv, st := usersServer(t, "infra", "aside")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	w := zqWorld{admin: admin}
	admin.want(t, "POST", "/api/v1/filters", map[string]any{"name": "wip", "jql": "status = in_progress"}, 201)
	old := zqStatusID(t, w, "in_progress")
	var wf struct{ ID int64 }
	b := admin.want(t, "POST", "/api/v1/workflows", map[string]any{"name": "later", "statuses": []map[string]any{
		{"key": "fresh", "label": "Fresh", "category": "backlog"}, {"key": "in_progress", "label": "Doing", "category": "active"},
		{"key": "ready", "label": "Ready", "category": "done"}}}, 201)
	if json.Unmarshal(b, &wf) != nil || wf.ID == 0 {
		t.Fatalf("процесс: %s", b)
	}
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "late", "prefix": "LAT", "name": "late", "workflow_id": wf.ID}, 201)
	admin.want(t, "POST", "/api/v1/issues", map[string]any{"project": "late", "title": "x"}, 201)
	admin.want(t, "PATCH", "/api/v1/issues/LAT-1", map[string]any{"status": "in_progress"}, 200)
	u, err := st.CreateUser(context.Background(), store.UserInput{Username: "erin", Password: "erin-password-1"})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, admin, "late", u.ID, "developer")
	erin := mustLogin(t, srv, "erin", "erin-password-1")
	for _, p := range []string{"/api/v1/filters?counts=1", "/api/v1/search?filter=wip"} {
		if b := string(erin.want(t, "GET", p, nil, 200)); !strings.Contains(b, "status = in_progress") {
			t.Errorf("%s: %s", p, b)
		}
	}
	var r struct {
		Items  []struct{ ID int64 }
		Counts map[string]int
	}
	b = erin.want(t, "GET", "/api/v1/filters?counts=1", nil, 200)
	if json.Unmarshal(b, &r) != nil || len(r.Items) != 1 || r.Counts[fmt.Sprint(r.Items[0].ID)] != 1 {
		t.Errorf("счётчик: %s", b)
	}
	if b := string(erin.want(t, "GET", "/api/v1/search?filter=wip", nil, 200)); !strings.Contains(b, "LAT-1") {
		t.Errorf("поиск: %s", b)
	}
	if b := string(erin.want(t, "GET", fmt.Sprintf("/api/v1/search?jql=status+%%3D+%%23%d", old), nil, 200)); strings.Contains(b, "LAT-1") {
		t.Errorf("чужой номер подтверждён поиском: %s", b)
	}
}

func TestStatusAndFilterLeaksDOSKA245(t *testing.T) {
	hid, clean := zqSeed(t, true), zqSeed(t, false)
	zqLabelTwin(t, hid)
	type ans struct {
		code int
		body string
	}
	ask := func(w zqWorld, method, path string, body any) ans {
		t.Helper()
		code, b := w.member.do(t, method, path, body)
		return ans{code, zqNorm(string(b))}
	}

	t.Run("прочие отказы одинаковы в обоих мирах", func(t *testing.T) {
		for _, r := range []struct {
			method, path string
			body         any
		}{
			{"PATCH", "/api/v1/issues/INF-2", map[string]any{"status": "zqstate"}},
			{"PATCH", "/api/v1/issues/INF-2", map[string]any{"project": "zqhid"}},
			{"PATCH", "/api/v1/issues/INF-2", map[string]any{"fix_version": "zqver"}},
			{"PATCH", "/api/v1/issues/INF-2", map[string]any{"parent": "ZQH-1"}},
			{"POST", "/api/v1/issues", map[string]any{"title": "x", "project": "zqhid"}},
			{"GET", "/api/v1/search?jql=fixVersion+%3D+zqver", nil},
			{"GET", "/api/v1/search?jql=status+%3D+zqstate", nil},
			{"GET", "/api/v1/search?jql=status+%3D+nope", nil},
			{"GET", "/api/v1/search?filter=zq-filter", nil},
			{"GET", "/api/v1/jql/suggest?q=status+%3D+%22In", nil},
		} {
			if got, want := ask(hid, r.method, r.path, r.body), ask(clean, r.method, r.path, r.body); got != want {
				t.Errorf("%s %s %v\nс чужим: %+v\nбез него: %+v", r.method, r.path, r.body, got, want)
			}
		}
	})
	t.Run("фильтр администратора показывает ключ чужого статуса", func(t *testing.T) {
		hid.admin.want(t, "POST", "/api/v1/filters", map[string]any{"name": "plain", "jql": "status = zqstate"}, 201)
		for who, get := range hid.readers {
			for _, p := range []string{"/api/v1/filters", "/search", "/search?filter=plain", "/backlog"} {
				if _, b := get(p); strings.Contains(string(b), "zqstate") {
					t.Errorf("%s, GET %s: виден zqstate", who, p)
				}
			}
		}
	})
	t.Run("номер чужого статуса раскрывается сохранением фильтра", func(t *testing.T) {
		id := zqStatusID(t, hid, "zqstate")
		got := ask(hid, "POST", "/api/v1/filters", map[string]any{"name": "probe", "jql": fmt.Sprintf("status = #%d", id)})
		none := ask(clean, "POST", "/api/v1/filters", map[string]any{"name": "probe", "jql": "status = #99999"})
		if got.code != none.code || strings.Contains(got.body, zqMark) {
			t.Errorf("чужой номер: %d %s\nнет такого: %d %s", got.code, got.body, none.code, none.body)
		}
	})
	t.Run("подпись статуса приводит ключ чужого процесса", func(t *testing.T) {
		in := map[string]any{"name": "label", "jql": `status = "In Progress"`}
		got, want := ask(hid, "POST", "/api/v1/filters", in), ask(clean, "POST", "/api/v1/filters", in)
		if want.code != 201 || got.code != want.code || strings.Contains(got.body, zqMark) {
			t.Errorf("с чужим: %d %s\nбез него: %d %s", got.code, got.body, want.code, want.body)
		}
	})
	t.Run("GET issues?status различает чужой и несуществующий статус", func(t *testing.T) {
		p := "/api/v1/issues?status=zqstate"
		if got, want := ask(hid, "GET", p, nil), ask(clean, "GET", p, nil); got != want {
			t.Errorf("с чужим: %+v\nбез него: %+v", got, want)
		}
	})
	t.Run("отказ правки и удаления фильтра называет чужие фильтры", func(t *testing.T) {
		var id int64
		for i := int64(1); i < 9 && id == 0; i++ {
			if _, b := hid.admin.do(t, "GET", fmt.Sprintf("/api/v1/filters/%d", i), nil); strings.Contains(string(b), "zq-filter") {
				id = i
			}
		}
		if id == 0 {
			t.Fatal("нет zq-filter")
		}
		for _, n := range []int64{id, 999} {
			p := fmt.Sprintf("/api/v1/filters/%d", n)
			for _, m := range []string{"PATCH", "DELETE"} {
				var in any
				if m == "PATCH" {
					in = map[string]any{"name": "renamed"}
				}
				if got := ask(hid, m, p, in); got.code != 404 || strings.Contains(got.body, zqMark) {
					t.Errorf("%s %s: %d %s", m, p, got.code, got.body)
				}
			}
		}
	})
}
