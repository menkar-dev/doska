package web

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

// A reader with hidden projects gets the days of a sprint from the issues they see, by another query than the administrator.
func TestBurndownForReaderWithHiddenProjects(t *testing.T) {
	hid := zqSeed(t, true)
	var list struct{ Items []struct{ ID int64 } }
	if err := json.Unmarshal(hid.admin.want(t, "GET", "/api/v1/sprints", nil, 200), &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("sprints: %v %+v", err, list)
	}
	id := list.Items[0].ID
	hid.admin.want(t, "POST", fmt.Sprintf("/api/v1/sprints/%d/start", id), map[string]any{}, 200)
	hid.admin.want(t, "PATCH", "/api/v1/issues/INF-3", map[string]any{"status": "done"}, 200)

	type day struct{ Scope, Remaining *int }
	check := func(who string, raw []byte) {
		t.Helper()
		var r struct{ Burndown []day }
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Errorf("%s: %v %s", who, err, zqCut(raw))
			return
		}
		if !slices.ContainsFunc(r.Burndown, func(d day) bool {
			return d.Scope != nil && d.Remaining != nil && *d.Scope == 5 && *d.Remaining == 3
		}) {
			t.Errorf("%s: no day with 3 of 5 points left: %s", who, zqCut(raw))
		}
	}
	look := func(state string, pages ...string) {
		t.Helper()
		for who, get := range hid.readers {
			for _, path := range []string{fmt.Sprintf("/api/v1/sprints/%d", id), fmt.Sprintf("/api/v1/reports/burndown?sprint=%d", id)} {
				code, raw := get(path)
				if code != 200 {
					t.Errorf("%s, %s: %s: %d %s", state, who, path, code, zqCut(raw))
					continue
				}
				check(state+", "+who+": "+path, raw)
			}
		}
		for _, path := range pages {
			if code, raw := hid.member.do(t, "GET", path, nil); code != 200 {
				t.Errorf("%s: %s: %d %s", state, path, code, zqCut(raw))
			}
		}
		for name, args := range map[string]map[string]any{"get_sprint": {"sprint": "Shared"}, "get_report": {"kind": "burndown", "sprint": "Shared"}} {
			ok, text := mcpTool(t, hid.srv, hid.bot, name, args)
			if !ok {
				t.Errorf("%s: %s: %s", state, name, zqCut([]byte(text)))
				continue
			}
			check(state+": "+name, []byte(text))
		}
	}
	look("active", "/sprints", "/reports", "/dashboard")
	hid.admin.want(t, "POST", fmt.Sprintf("/api/v1/sprints/%d/complete", id), map[string]any{"move_to": "backlog"}, 200)
	look("closed", fmt.Sprintf("/sprints/%d", id), "/reports")
}
