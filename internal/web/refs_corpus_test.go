package web

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Разбор ссылок: на задачу («12», «#12», ключ, прежний ключ, JSON-значение) и на спринт («active», «next», номер,
// имя) через REST и MCP — каждый отказ на en и ru; дамп таблиц — байт в байт.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run TestRefsCorpus (на SQLite и с -tags pg).
func TestRefsCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	h0, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	h := &adm{t: t, srv: httptest.NewServer(h0), st: st}
	t.Cleanup(func() { h.srv.Close(); st.Close() })

	h.one("project dev", "POST", "/api/projects", map[string]any{"key": "dev", "prefix": "dv", "author": "claude-dev"})
	h.one("project ops", "POST", "/api/projects", map[string]any{"key": "ops", "prefix": "op", "author": "claude-dev"})
	a := h.task("dev", "Раз", nil)
	b := h.task("dev", "Два", nil)
	c := h.task("ops", "Три", nil)
	h.one("prefix change", "PATCH", "/api/projects/dev", map[string]any{"prefix": "dx", "author": "claude-dev"})
	h.one("move task", "PATCH", fmt.Sprintf("/api/tasks/%d", c), map[string]any{"project": "dev", "author": "claude-dev"})

	// Ссылка на задачу в пути.
	for _, ref := range []string{"1", "%231", "DX-1", "dx-1", "DX-001", "DV-1", "dv-2", "OP-1", "%23DX-2", "DX-0", "DX-99", "ZZ-1", "0", "-5", "abc", "DX1", "A-1", "99999999999999999999", "%20DX-1%20"} {
		h.both("path ref "+ref, "GET", "/api/tasks/"+ref, nil)
	}
	h.mcpRead("mcp ref key", "get_task", map[string]any{"id": "DX-1", "fields": []string{"status"}})
	h.mcpRead("mcp ref old key", "get_task", map[string]any{"id": "DV-2", "fields": []string{"status"}})
	h.mcpRead("mcp ref bad", "get_task", map[string]any{"id": "x-y-z"})
	h.mcpRead("mcp ref unknown", "get_task", map[string]any{"id": "DX-77"})
	h.mcpRead("mcp ref zero", "get_task", map[string]any{"id": 0})
	h.mcpRead("mcp ref float", "get_task", map[string]any{"id": 1.5})
	h.mcpRead("mcp ref negative", "get_task", map[string]any{"id": -2})

	// Ссылка из JSON-значения: связь, родитель.
	lk := fmt.Sprintf("/api/tasks/%d/links", a)
	h.both("link to float", "POST", lk, map[string]any{"type": "relates_to", "to": 1.5, "author": "claude-dev"})
	h.both("link to negative", "POST", lk, map[string]any{"type": "relates_to", "to": -1, "author": "claude-dev"})
	h.both("link to bool", "POST", lk, map[string]any{"type": "relates_to", "to": true, "author": "claude-dev"})
	h.both("link to object", "POST", lk, map[string]any{"type": "relates_to", "to": map[string]any{"x": 1}, "author": "claude-dev"})
	h.both("link to list", "POST", lk, map[string]any{"type": "relates_to", "to": []int{1}, "author": "claude-dev"})
	h.both("link to empty", "POST", lk, map[string]any{"type": "relates_to", "to": "", "author": "claude-dev"})
	h.both("link to missing", "POST", lk, map[string]any{"type": "relates_to", "author": "claude-dev"})
	h.both("link to unknown key", "POST", lk, map[string]any{"type": "relates_to", "to": "DX-77", "author": "claude-dev"})
	h.both("link to bad string", "POST", lk, map[string]any{"type": "relates_to", "to": "nope", "author": "claude-dev"})
	h.one("link to number", "POST", lk, map[string]any{"type": "relates_to", "to": b, "author": "claude-dev"})
	h.one("link to key", "POST", lk, map[string]any{"type": "blocks", "to": "DX-3", "author": "claude-dev"})
	h.one("link to old key", "POST", lk, map[string]any{"type": "duplicates", "to": "OP-1", "author": "claude-dev"})
	h.one("link to hash", "POST", lk, map[string]any{"type": "relates_to", "to": fmt.Sprintf("#%d", c), "author": "claude-dev"})
	h.both("parent unknown key", "PATCH", fmt.Sprintf("/api/tasks/%d", b), map[string]any{"parent": "DX-77", "author": "claude-dev"})
	h.both("parent bad", "PATCH", fmt.Sprintf("/api/tasks/%d", b), map[string]any{"parent": "???", "author": "claude-dev"})
	h.both("parent zero", "PATCH", fmt.Sprintf("/api/tasks/%d", b), map[string]any{"parent": "0", "author": "claude-dev"})
	h.one("parent key", "PATCH", fmt.Sprintf("/api/tasks/%d", b), map[string]any{"parent": "DX-1", "author": "claude-dev"})
	h.one("create with parent key", "POST", "/api/tasks", map[string]any{"title": "Ребёнок", "project": "dev", "parent": "DX-1", "author": "claude-dev"})
	h.both("create with bad parent", "POST", "/api/tasks", map[string]any{"title": "Ребёнок", "project": "dev", "parent": "DX-77", "author": "claude-dev"})
	h.both("create bad blocker", "POST", "/api/tasks", map[string]any{"title": "x", "project": "dev", "blocked_by": []string{"nope"}, "author": "claude-dev"})

	// Ссылка на спринт при создании и правке задачи.
	task := func(sprint string) (string, map[string]any) {
		return "/api/tasks", map[string]any{"title": "В спринт", "project": "dev", "sprint": sprint, "author": "claude-dev"}
	}
	sprintRef := func(name, ref string, both bool) {
		p, body := task(ref)
		if both {
			h.both("create sprint "+name, "POST", p, body)
		} else {
			h.one("create sprint "+name, "POST", p, body)
		}
	}
	sprintRef("none", "none", false)
	sprintRef("dash", "-", false)
	sprintRef("zero", "0", false)
	sprintRef("backlog", "backlog", false)
	sprintRef("blank", "  ", false)
	sprintRef("active none", "active", true)
	sprintRef("current none", "current", true)
	sprintRef("next none", "next", true)
	sprintRef("unknown", "ghost", true)
	sprintRef("unknown number", "999", true)
	sprintRef("unknown hash", "#999", true)
	s1 := h.id(h.one("sprint S1", "POST", "/api/sprints", map[string]any{"name": "S1", "start_date": "2026-12-01", "author": "claude-dev"}))
	s2 := h.id(h.one("sprint S2", "POST", "/api/sprints", map[string]any{"name": "S2", "start_date": "2026-12-08", "author": "claude-dev"}))
	h.id(h.one("sprint S3", "POST", "/api/sprints", map[string]any{"name": "S3", "author": "claude-dev"}))
	sprintRef("active none started", "active", true)
	sprintRef("next", "NEXT", false)
	sprintRef("name", "S2", false)
	sprintRef("name unknown case", "s2", true)
	sprintRef("number", fmt.Sprint(s1), false)
	sprintRef("hash", "#"+fmt.Sprint(s2), false)
	h.one("sprint S1 start", "POST", fmt.Sprintf("/api/sprints/%d/start", s1), map[string]any{"author": "claude-dev"})
	sprintRef("active", "Active", false)
	sprintRef("current", "current", false)
	sprintRef("next after start", "next", false)
	h.one("sprint S1 complete", "POST", fmt.Sprintf("/api/sprints/%d/complete", s1), map[string]any{"author": "claude-dev"})
	sprintRef("closed by number", fmt.Sprint(s1), true)
	sprintRef("closed by name", "S1", true)
	sprintRef("active after complete", "active", true)
	pt := fmt.Sprintf("/api/tasks/%d", a)
	h.one("patch sprint name", "PATCH", pt, map[string]any{"sprint": "S2", "author": "claude-dev"})
	h.one("patch sprint leave", "PATCH", pt, map[string]any{"sprint": "none", "author": "claude-dev"})
	h.both("patch sprint closed", "PATCH", pt, map[string]any{"sprint": "S1", "author": "claude-dev"})
	h.both("patch sprint unknown", "PATCH", pt, map[string]any{"sprint": "ghost", "author": "claude-dev"})
	h.mcpOne("mcp sprint ref name", "update_task", map[string]any{"id": a, "sprint": "S2"})
	h.mcpBoth("mcp sprint ref unknown", "update_task", map[string]any{"id": a, "sprint": "ghost"})
	h.mcpRead("mcp sprint get unknown", "get_sprint", map[string]any{"sprint": "ghost"})
	h.mcpRead("mcp sprint get next", "get_sprint", map[string]any{"sprint": "next"})
	h.mcpRead("mcp sprint get active none", "get_sprint", map[string]any{"sprint": "active"})
	h.mcpRead("mcp sprint get hash", "get_sprint", map[string]any{"sprint": "#" + fmt.Sprint(s2)})
	h.mcpRead("mcp sprint get float", "get_sprint", map[string]any{"sprint": "1e3"})

	// JQL: ключи и номера в сравнениях.
	for _, q := range []string{"parent = DX-1", "parent = nope", "key = DX-2", "id = %2399", "blocked_by = DX-3"} {
		h.both("jql "+q, "GET", "/api/tasks?jql="+strings.ReplaceAll(q, " ", "%20"), nil)
	}

	dumpAdmin(t, st, &h.out)
	noSecrets(t, h.out.String())
	compareAdminGolden(t, "refs", stableStamps(h.out.String()))
}

// mcpRead — вызов инструмента чтения: у него нет поля author.
func (h *adm) mcpRead(name, tool string, args map[string]any) {
	h.t.Helper()
	for _, lang := range []string{"en", "ru"} {
		fmt.Fprintf(&h.out, "## mcp %s [%s]\n", name, lang)
		a := map[string]any{}
		for k, v := range args {
			a[k] = v
		}
		if lang == "ru" {
			a["lang"] = "ru"
		}
		txt, isErr := toolText(h.t, mcpCall(h.t, h.srv, "tools/call", map[string]any{"name": tool, "arguments": a}))
		fmt.Fprintf(&h.out, "-- mcp %s err=%v\n%s\n", tool, isErr, txt)
	}
}
