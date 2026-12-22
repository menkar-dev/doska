package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// REST ролей, групп, схем и участников проекта: администратор в интерфейсе — да, токен — нет, участник с
// administer распоряжается участниками своего проекта. Имена и пароли выдуманные.
func TestPermissionsREST(t *testing.T) {
	srv, _ := usersServer(t, "infra", "docs")
	admin := mustLogin(t, srv, "owner", "owner-password-1")

	var mia service.UserDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/users", map[string]any{"username": "mia", "password": "mia-password-1", "role": "member"}, 201), &mia)
	var roles struct{ Items []*service.RoleDTO }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/roles", nil, 200), &roles)
	if len(roles.Items) != 3 {
		t.Fatalf("роли посева: %+v", roles.Items)
	}
	admin.want(t, "POST", "/api/v1/roles", map[string]any{"key": "lead", "name": "Lead"}, 201)
	admin.want(t, "PATCH", "/api/v1/roles/lead", map[string]any{"name": "Team lead"}, 200)
	admin.want(t, "POST", "/api/v1/groups", map[string]any{"key": "ops", "name": "Ops", "members": []int64{mia.ID}}, 201)
	var sc service.SchemeDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/permission-schemes", map[string]any{"name": "Leads",
		"grants": map[string][]string{"browse": {"lead"}, "administer": {"lead"}}}, 201), &sc)
	admin.want(t, "PUT", "/api/v1/projects/infra/access/scheme", map[string]any{"scheme": sc.ID}, 200)
	admin.want(t, "PUT", "/api/v1/projects/infra/access/members", map[string]any{"subject_kind": "group", "subject": "ops", "role": "lead"}, 200)
	var acc service.ProjectAccessDTO
	json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/infra/access", nil, 200), &acc)
	if acc.Scheme != sc.ID || len(acc.Members) == 0 {
		t.Fatalf("доступ к проекту: %+v", acc)
	}
	if out := admin.want(t, "DELETE", "/api/v1/roles/lead", nil, 409); !strings.Contains(string(out), "err.perm.role_in_use") {
		t.Fatalf("удаление занятой роли: %s", out)
	}
	admin.want(t, "DELETE", fmt.Sprintf("/api/v1/permission-schemes/%d", sc.ID), nil, 409)

	// Токеном права не раздаются.
	for _, r := range [][2]string{{"GET", "/api/v1/roles"}, {"POST", "/api/v1/groups"}, {"PUT", "/api/v1/projects/infra/access/members"}} {
		if code, _ := asAgent(t, srv, r[0], r[1], map[string]any{"key": "x", "name": "x"}); code != 403 {
			t.Errorf("%s %s по токену: %d", r[0], r[1], code)
		}
	}

	// Участник с administer в infra: участники infra — да, docs и роли — нет.
	mi := mustLogin(t, srv, "mia", "mia-password-1")
	mi.want(t, "GET", "/api/v1/projects/infra/access", nil, 200)
	mi.want(t, "PUT", "/api/v1/projects/infra/access/members", map[string]any{"subject_kind": "user", "subject": fmt.Sprint(mia.ID), "role": "viewer"}, 200)
	mi.want(t, "GET", "/api/v1/projects/docs/access", nil, 403)
	mi.want(t, "POST", "/api/v1/roles", map[string]any{"key": "boss", "name": "Boss"}, 403)
}
