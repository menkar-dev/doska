package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// Участника убрали, пока у другого он ещё в списке: смена роли его не возвращает.
func TestMemberSeenDOSKA272(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mia, _ := newUser(t, admin, "mia")
	admin.want(t, "POST", "/api/v1/groups", map[string]any{"key": "ops", "name": "Ops team"}, 201)
	const url = "/api/v1/projects/infra/access/members"
	for _, who := range []struct{ kind, subject, label string }{{"user", fmt.Sprint(mia.ID), "mia"}, {"group", "ops", "Ops team"}} {
		t.Run(who.kind, func(t *testing.T) {
			put := func(role string, seen any, code int) []byte {
				b := map[string]any{"subject_kind": who.kind, "subject": who.subject, "role": role}
				if seen != nil {
					b["if_seen"] = map[string]any{"role": seen}
				}
				return admin.want(t, "PUT", url, b, code)
			}
			now := func() string {
				var acc service.ProjectAccessDTO
				json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/infra/access", nil, 200), &acc)
				for _, m := range acc.Members {
					if m.SubjectKind == who.kind && m.Subject == who.subject {
						return m.Role
					}
				}
				return ""
			}
			put("viewer", "", 200) // добавление
			put("developer", "viewer", 200)
			put("", nil, 200)
			refused(t, put("administrator", "developer", 409), who.label, "removed")
			if got := now(); got != "" {
				t.Fatalf("убранный участник вернулся: %s", got)
			}
			put("", "developer", 200) // уже убран — делать нечего

			put("viewer", nil, 200) // без if_seen — как прежде
			refused(t, put("administrator", "", 409), who.label, "already", "Viewer")
			refused(t, put("administrator", "developer", 409), who.label, "Developer", "Viewer")
			if got := now(); got != "viewer" {
				t.Fatalf("чужая роль затёрта: %s", got)
			}
			put("viewer", "developer", 200) // другой уже поставил то же самое

			// Снятие и смена роли разом: в каком бы порядке ни прошли, участника нет.
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				admin.do(t, "PUT", url, map[string]any{"subject_kind": who.kind, "subject": who.subject, "role": ""})
			}()
			go func() {
				defer wg.Done()
				admin.do(t, "PUT", url, map[string]any{"subject_kind": who.kind, "subject": who.subject, "role": "developer", "if_seen": map[string]any{"role": "viewer"}})
			}()
			wg.Wait()
			if got := now(); got != "" {
				t.Fatalf("после одновременных правок: %s", got)
			}
		})
	}
}

// Проекту и доске назначили схему строже: выбор со старой страницы её не снимает.
func TestSchemeChoiceSeenDOSKA272(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	scheme := func(name string) int64 {
		var sc service.SchemeDTO
		json.Unmarshal(admin.want(t, "POST", "/api/v1/permission-schemes", map[string]any{"name": name, "grants": map[string][]string{"browse": {"viewer"}}}, 201), &sc)
		return sc.ID
	}
	strict, docs := scheme("Strict"), scheme("Docs")
	def := func() int64 {
		var all struct{ Items []*service.SchemeDTO }
		json.Unmarshal(admin.want(t, "GET", "/api/v1/permission-schemes", nil, 200), &all)
		for _, x := range all.Items {
			if x.Default {
				return x.ID
			}
		}
		return 0
	}

	t.Run("проект", func(t *testing.T) {
		const url = "/api/v1/projects/infra/access/scheme"
		put := func(id int64, seen any, code int) []byte {
			return admin.want(t, "PUT", url, map[string]any{"scheme": id, "if_seen": map[string]any{"scheme": seen}}, code)
		}
		put(strict, 0, 200)
		refused(t, put(docs, 0, 409), "By default", "Strict")
		var acc service.ProjectAccessDTO
		json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/infra/access", nil, 200), &acc)
		if acc.Scheme != strict {
			t.Fatalf("схема проекта: %d", acc.Scheme)
		}
		refused(t, put(0, 999, 409), "#999", "Strict")
		put(docs, strict, 200)
		admin.want(t, "PUT", url, map[string]any{"scheme": 0}, 200)
	})
	t.Run("по умолчанию", func(t *testing.T) {
		patch := func(id int64, seen any, code int) []byte {
			return admin.want(t, "PATCH", fmt.Sprintf("/api/v1/permission-schemes/%d", id), map[string]any{"is_default": true, "if_seen": map[string]any{"default_scheme": seen}}, code)
		}
		first := def()
		patch(strict, first, 200)
		r := refused(t, patch(docs, first, 409), "Strict")
		if len(r.Changes) != 1 || def() != strict {
			t.Fatalf("схема по умолчанию %d, отказ %v", def(), r.Changes)
		}
		patch(strict, first, 200) // уже она
		patch(docs, strict, 200)
		admin.want(t, "PATCH", fmt.Sprintf("/api/v1/permission-schemes/%d", first), map[string]any{"is_default": true}, 200)
		if def() != first {
			t.Fatal("без if_seen схема по умолчанию не сменилась")
		}
	})
}

// if_seen без прежнего значения изменяемого поля — ошибка запроса, а не запись без сверки.
func TestSeenIncompleteDOSKA272(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mia, _ := newUser(t, admin, "mia")
	admin.want(t, "POST", "/api/v1/groups", map[string]any{"key": "ops", "name": "Ops"}, 201)
	var sc service.SchemeDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/permission-schemes", map[string]any{"name": "Docs", "grants": map[string][]string{}}, 201), &sc)
	var wf service.WorkflowDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/workflows", map[string]any{"name": "Flow", "statuses": []service.StatusDTO{
		{Key: "idea", Label: "Idea", Color: "#868e96", Category: "backlog"}, {Key: "end", Label: "End", Color: "#868e96", Category: "done"}}}, 201), &wf)
	type m = map[string]any
	scheme := fmt.Sprintf("/api/v1/permission-schemes/%d", sc.ID)
	for _, c := range []struct {
		method, url string
		body, seen  m
		missing     string
	}{
		{"PATCH", "/api/v1/groups/ops", m{"members": []int64{mia.ID}}, m{}, "members"},
		{"PATCH", "/api/v1/groups/ops", m{"members": []int64{mia.ID}}, m{"name": "Ops"}, "members"},
		{"PATCH", "/api/v1/groups/ops", m{"name": "X", "members": []int64{mia.ID}}, m{"members": []int64{}}, "name"},
		{"PATCH", scheme, m{"grants": m{"edit": []string{"viewer"}}}, m{}, "grants"},
		{"PATCH", scheme, m{"name": "X"}, m{"grants": m{}}, "name"},
		{"PATCH", scheme, m{"is_default": true}, m{"name": "Docs"}, "default_scheme"},
		{"PUT", fmt.Sprintf("/api/v1/workflows/%d", wf.ID), m{"name": "X", "statuses": wf.Statuses, "transitions": wf.Transitions}, m{"name": "Flow", "statuses": wf.Statuses}, "transitions"},
		{"PUT", "/api/v1/projects/infra/access/scheme", m{"scheme": sc.ID}, m{}, "scheme"},
		{"PUT", "/api/v1/projects/infra/access/members", m{"subject_kind": "user", "subject": fmt.Sprint(mia.ID), "role": "viewer"}, m{}, "role"},
	} {
		c.body["if_seen"] = c.seen
		if out := string(admin.want(t, c.method, c.url, c.body, 400)); !strings.Contains(out, "if_seen."+c.missing) {
			t.Errorf("%s %v: %s", c.url, c.seen, out)
		}
	}
	if got := memberRole(t, admin, "infra", mia.ID); got != "" {
		t.Errorf("запись прошла: %s", got)
	}
}

// Отказ называет не больше десяти имён, неизвестных — номерами.
func TestGroupSeenManyNamesDOSKA272(t *testing.T) {
	srv, _ := usersServer(t)
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	seen := []int64{}
	for i := range 11 {
		u, _ := newUser(t, admin, fmt.Sprintf("user%02d", i))
		seen = append(seen, u.ID)
	}
	admin.want(t, "POST", "/api/v1/groups", map[string]any{"key": "ops", "name": "Ops"}, 201)
	out := admin.want(t, "PATCH", "/api/v1/groups/ops", map[string]any{"members": []int64{}, "if_seen": map[string]any{"members": append([]int64{90001}, seen...)}}, 409)
	if r := refused(t, out, "#90001, user00", "user08 and 2 more"); strings.Contains(r.Error, "user09") {
		t.Errorf("лишние имена: %s", r.Error)
	}
}
