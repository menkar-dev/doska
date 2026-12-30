package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func TestUndoMoveRights(t *testing.T) {
	srv, _, admin, grant := rightsBoard(t)
	tok, _ := agentWithRole(t, srv, admin, "bot-crew", "crew")
	admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201)
	// начатая уходит из спринта только через To Do
	f := store.DoskaFlow()
	f.Statuses[1].Queue = true
	var wf struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/workflows", map[string]any{"name": f.Name, "statuses": f.Statuses, "transitions": f.Transitions}, 201), &wf)
	admin.want(t, "POST", "/api/v1/projects/infra/workflow", map[string]any{"workflow_id": wf.ID, "mapping": map[string]string{"todo": "backlog"}}, 200)
	type card struct {
		ID        int64
		Status    string
		UpdatedAt string `json:"updated_at"`
	}
	get := func(id int64) (c card) {
		json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &c)
		return
	}
	mk := func(project string) int64 {
		var c card
		json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": project}, 201), &c)
		return c.ID
	}
	patch := func(token string, id int64, body map[string]any) {
		t.Helper()
		if code, out := withToken(t, srv, token, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), body); code != 200 {
			t.Fatalf("%v: %d %s", body, code, out)
		}
	}
	undo := func(token string, id int64, stamp, author string, want int, word string) {
		t.Helper()
		body := map[string]any{"ids": []int64{id}, "if_updated_at": map[string]string{fmt.Sprint(id): stamp}, "author": author}
		if code, out := withToken(t, srv, token, "POST", "/api/v1/issues/undo-move", body); code != want || !strings.Contains(string(out), word) {
			t.Errorf("undo %d: %d, ждали %d %q: %s", id, code, want, word, out)
		}
	}

	// добавил под одним правом планировать — под ним же и отменяет
	grant("plan")
	a := mk("infra")
	patch(tok, a, map[string]any{"sprint": "S1"})
	grant()
	undo(tok, a, get(a).UpdatedAt, "", 403, "plan")
	grant("plan")
	undo(tok, a, get(a).UpdatedAt, "", 200, "")

	// начатая ушла через To Do: назад — только с правом менять статус
	grant("plan", "transition")
	b := mk("infra")
	patch(tok, b, map[string]any{"sprint": "S1"})
	patch(tok, b, map[string]any{"status": "in_progress"})
	patch(tok, b, map[string]any{"sprint": "backlog"})
	left := get(b)
	grant("plan")
	undo(tok, b, left.UpdatedAt, "", 403, "transition")
	if got := get(b); got.UpdatedAt != left.UpdatedAt {
		t.Errorf("отказ изменил задачу")
	}
	grant("plan", "transition")
	undo(tok, b, left.UpdatedAt, "", 200, "")

	// чужого проекта не видно: смотреть оставлено только участникам с ролью crew
	hidden := mk("docs")
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", hidden), map[string]any{"sprint": "S1"}, 200)
	var schemes struct{ Items []struct{ ID int64 } }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/permission-schemes", nil, 200), &schemes)
	grants := seededGrants(t, admin)
	grants["browse"], grants["plan"] = []string{"crew"}, append(grants["plan"], "crew")
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/permission-schemes/%d", schemes.Items[0].ID), map[string]any{"grants": grants}, 200)
	undo(tok, hidden, get(hidden).UpdatedAt, "", 404, "")

	// общим токеном можно назваться кем угодно, но отменяет всё равно тот, чьим именем переносили
	d := mk("infra")
	patch(usersToken, d, map[string]any{"sprint": "S1", "author": "script"})
	undo(usersToken, d, get(d).UpdatedAt, "other", 409, "somebody else")
	undo(usersToken, d, get(d).UpdatedAt, "script", 200, "")
}
