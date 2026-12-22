package web

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

type seenReply struct {
	Code    string               `json:"code"`
	Error   string               `json:"error"`
	Changes []string             `json:"changes"`
	Now     *service.WorkflowDTO `json:"now"`
}

func refused(t *testing.T, out []byte, parts ...string) seenReply {
	t.Helper()
	var r seenReply
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatal(err)
	}
	if r.Code != "err.conflict.seen" {
		t.Errorf("код отказа: %s", out)
	}
	for _, p := range parts {
		if !strings.Contains(r.Error, p) || !strings.Contains(strings.Join(r.Changes, "\n"), p) {
			t.Errorf("в отказе нет %q: %s", p, out)
		}
	}
	return r
}

// Двое открыли группу; первый отозвал доступ — второе сохранение его не возвращает.
func TestGroupSeenDOSKA271(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	id := map[string]int64{}
	for _, n := range []string{"mia", "noa", "zed"} {
		var u service.UserDTO
		json.Unmarshal(admin.want(t, "POST", "/api/v1/users", map[string]any{"username": n, "password": n + "-password-1", "role": "member"}, 201), &u)
		id[n] = u.ID
	}
	both := []int64{id["mia"], id["noa"]}
	admin.want(t, "POST", "/api/v1/groups", map[string]any{"key": "ops", "name": "Ops", "members": both}, 201)
	members := func() []int64 {
		var gs struct{ Items []*service.GroupDTO }
		json.Unmarshal(admin.want(t, "GET", "/api/v1/groups", nil, 200), &gs)
		return gs.Items[0].Members
	}
	const url = "/api/v1/groups/ops"
	admin.want(t, "PATCH", url, map[string]any{"members": []int64{id["mia"]}, "if_seen": map[string]any{"members": both}}, 200)

	second := map[string]any{"members": []int64{id["mia"], id["noa"], id["zed"]}, "if_seen": map[string]any{"members": both}}
	r := refused(t, admin.want(t, "PATCH", url, second, 409), "noa")
	if strings.Contains(r.Error, "mia") || strings.Contains(r.Error, "zed") {
		t.Errorf("в отказе то, что другие не меняли: %s", r.Error)
	}
	if got := members(); !slices.Equal(got, []int64{id["mia"]}) {
		t.Fatalf("отозванный доступ вернулся: %v", got)
	}
	// Состав сверяется как набор; изменённое другое поле не мешает.
	admin.want(t, "PATCH", url, map[string]any{"name": "Ops team"}, 200)
	second["if_seen"] = map[string]any{"members": []int64{id["mia"], id["mia"]}}
	admin.want(t, "PATCH", url, second, 200)
	refused(t, admin.want(t, "PATCH", url, map[string]any{"name": "X", "if_seen": map[string]any{"name": "Ops"}}, 409), "Ops team")
	// Без if_seen — как прежде.
	admin.want(t, "PATCH", url, map[string]any{"members": both}, 200)
	if got := members(); !slices.Equal(got, both) {
		t.Fatalf("старый клиент: %v", got)
	}

	// Одновременные сохранения с одним if_seen: проходит ровно одно.
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, n := range []string{"mia", "noa"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = admin.do(t, "PATCH", url, map[string]any{"members": []int64{id[n]}, "if_seen": map[string]any{"members": both}})
		}()
	}
	wg.Wait()
	if codes[0]+codes[1] != 200+409 {
		t.Fatalf("ответы %v, ждали один 200 и один 409", codes)
	}
}

func TestSchemeSeenDOSKA271(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	seen := map[string][]string{"browse": {"viewer", "developer"}, "edit": {"developer", "viewer"}}
	var sc service.SchemeDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/permission-schemes", map[string]any{"name": "Docs", "grants": seen}, 201), &sc)
	url := fmt.Sprintf("/api/v1/permission-schemes/%d", sc.ID)
	first := map[string][]string{"browse": {"viewer", "developer"}, "edit": {"developer"}, "comment": {"viewer"}}
	admin.want(t, "PATCH", url, map[string]any{"grants": first, "if_seen": map[string]any{"grants": seen}}, 200)

	second := map[string]any{"grants": map[string][]string{"browse": {"viewer"}, "edit": {"developer", "viewer"}}, "if_seen": map[string]any{"grants": seen}}
	r := refused(t, admin.want(t, "PATCH", url, second, 409), "Edit", "Viewer", "Comment")
	if len(r.Changes) != 2 || strings.Contains(r.Error, "Developer") {
		t.Errorf("в отказе то, что другие не меняли: %v", r.Changes)
	}
	var all struct{ Items []*service.SchemeDTO }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/permission-schemes", nil, 200), &all)
	for _, x := range all.Items {
		if x.ID == sc.ID && !slices.Equal(x.Grants["edit"], []string{"developer"}) {
			t.Fatalf("отозванное право вернулось: %v", x.Grants)
		}
	}
	first["delete"] = []string{}
	second["if_seen"] = map[string]any{"grants": first}
	admin.want(t, "PATCH", url, second, 200)
	delete(second, "if_seen")
	second["grants"] = seen
	admin.want(t, "PATCH", url, second, 200)
}

func TestWorkflowSeenDOSKA271(t *testing.T) {
	srv, _ := usersServer(t)
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	st := func(key, cat string) service.StatusDTO {
		return service.StatusDTO{Key: key, Label: strings.ToUpper(key), Color: "#868e96", Category: cat}
	}
	var wf service.WorkflowDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/workflows", map[string]any{"name": "Flow",
		"statuses":    []service.StatusDTO{st("idea", "backlog"), st("work", "active"), st("hold", "waiting"), st("old", "active"), st("end", "done")},
		"transitions": []service.TransitionDTO{{From: "idea", To: "work"}, {From: "work", To: "end"}}}, 201), &wf)
	url := fmt.Sprintf("/api/v1/workflows/%d", wf.ID)
	body := func(w service.WorkflowDTO, seen *service.WorkflowDTO) map[string]any {
		b := map[string]any{"name": w.Name, "statuses": w.Statuses, "transitions": w.Transitions}
		if seen != nil {
			b["if_seen"] = map[string]any{"name": seen.Name, "statuses": seen.Statuses, "transitions": seen.Transitions}
		}
		return b
	}
	read := func() (w service.WorkflowDTO) {
		json.Unmarshal(admin.want(t, "GET", url, nil, 200), &w)
		return
	}
	orig := read()

	// Первый: переименовал ключ, удалил и завёл статус, снял переход, назначил «ждёт владельца».
	one := orig
	one.Statuses = slices.Clone(orig.Statuses)
	one.Statuses[1].Key = "doing"
	one.Statuses[2].WaitsOwner = true
	one.Statuses[3] = st("check", "active")
	one.Transitions = []service.TransitionDTO{{From: "idea", To: "doing"}, {From: "doing", To: "check"}}
	admin.want(t, "PUT", url, body(one, &orig), 200)
	now := read()

	mine := orig
	mine.Name = "Flow 2"
	for _, dry := range []bool{true, false} {
		b := body(mine, &orig)
		b["dry_run"] = dry
		r := refused(t, admin.want(t, "PUT", url, b, 409), "CHECK", "OLD", "doing", "HOLD", "WORK → CHECK", "WORK → END")
		if strings.Contains(r.Error, "IDEA") {
			t.Errorf("в отказе то, что другие не меняли: %s", r.Error)
		}
		if r.Now == nil || r.Now.Name != "Flow" || len(r.Now.Statuses) != 5 || r.Now.Statuses[1].ID != now.Statuses[1].ID {
			t.Fatalf("нынешний процесс в отказе: %+v", r.Now)
		}
	}
	if got := read(); got.Name != "Flow" || len(got.Transitions) != 2 {
		t.Fatalf("чужая правка затёрта: %+v", got)
	}
	// Осознанное повторение — относительно нынешнего; удалённый статус заводится заново.
	mine.Statuses = slices.Clone(orig.Statuses)
	mine.Statuses[3].ID = 0
	admin.want(t, "PUT", url, body(mine, &now), 200)
	if got := read(); got.Name != "Flow 2" || got.Statuses[1].Key != "work" || got.Statuses[3].Key != "old" {
		t.Fatalf("после повторного сохранения: %+v", got)
	}
	// Без if_seen — как прежде.
	w := read()
	w.Transitions = nil
	b := body(w, nil)
	b["transitions"] = []service.TransitionDTO{}
	admin.want(t, "PUT", url, b, 200)
}
