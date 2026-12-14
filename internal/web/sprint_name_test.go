package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// имя спринта сохраняется при создании и правке — и у запланированного, и у
// идущего; у запланированного одно поле «конец».
func TestSprintNameAndSingleEndField(t *testing.T) {
	srv, st := newSecureServer(t)
	store.Must(t, store.ErrOnly(st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"})))
	ck := login(t, srv)
	org := header("Origin", srv.URL)
	js := header("Content-Type", "application/json")
	send := func(method, path, body string, want int) string {
		t.Helper()
		resp, out := do(t, method, srv.URL+path, body, withCk(ck), org, js)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, out)
		}
		return out
	}
	var sp service.SprintDTO
	json.Unmarshal([]byte(send("POST", "/api/sprints",
		`{"name":"Альфа","goal":"","start_date":"","end_date":"2099-01-10","capacity":0,"author":"владелец"}`, 201)), &sp)
	if sp.Name != "Альфа" {
		t.Fatalf("создание с именем: %+v", sp)
	}
	send("PATCH", fmt.Sprintf("/api/sprints/%d", sp.ID), `{"name":"Альфа-2","start_date":"","end_date":"2099-01-10","capacity":0,"author":"владелец"}`, 200)
	_, page := do(t, "GET", srv.URL+"/sprints?project=infra", "", withCk(ck))
	art := page[strings.Index(page, fmt.Sprintf(`data-sprint="%d"`, sp.ID)):]
	art = art[:strings.Index(art, "</article>")]
	if !strings.Contains(art, "Альфа-2") || strings.Count(art, `name="end_date"`) != 1 {
		t.Fatalf("запланированный: имя и одно поле «конец»: %d полей", strings.Count(art, `name="end_date"`))
	}

	send("POST", fmt.Sprintf("/api/sprints/%d/start", sp.ID), `{"goal":"цель","author":"владелец"}`, 200)
	out := send("PATCH", fmt.Sprintf("/api/sprints/%d", sp.ID), `{"name":"Бета","goal":"новая цель","end_date":"2099-01-20","author":"владелец"}`, 200)
	json.Unmarshal([]byte(out), &sp)
	if sp.Name != "Бета" || sp.Goal != "новая цель" || sp.EndDate != "2099-01-20" || sp.State != "active" {
		t.Fatalf("правка идущего: %+v", sp)
	}
	_, page = do(t, "GET", srv.URL+"/sprints?project=infra", "", withCk(ck))
	art = page[strings.Index(page, `class="sprint active"`):]
	art = art[:strings.Index(art, "</article>")]
	if !strings.Contains(art, fmt.Sprintf(`data-sprint-edit="%d"`, sp.ID)) || !strings.Contains(art, `value="Бета"`) || strings.Count(art, `name="end_date"`) != 1 {
		t.Fatalf("у идущего спринта нет формы правки имени/цели/конца")
	}
}
