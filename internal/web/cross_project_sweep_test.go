package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

type sweepFixture struct {
	mine, other, theirs, comment, attachment, worklog, version int64
}

// Everything in "zebra" carries one of the words named() looks for.
func sweepBoard(t *testing.T, e *oneProject) (f sweepFixture) {
	t.Helper()
	ctx := context.Background()
	files, err := store.NewFiles(t.TempDir(), 1<<20, 24*time.Hour)
	store.Must(t, err)
	e.st.Files = files
	f.mine, f.other = e.card(t, "infra", "mine"), e.card(t, "infra", "mine too")
	f.theirs = e.card(t, "zebra", "walrus one")
	child := e.card(t, "zebra", "walrus child")
	ids := map[string]int64{}
	for _, name := range []string{"bot-one", "bot-dev-1"} {
		ids[name] = int64(e.count(t, fmt.Sprintf(`SELECT id FROM users WHERE author = '%s'`, name)))
		setRole(t, e.admin, "zebra", ids[name], "developer")
	}
	// subscribed while they still had a role there
	e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", f.theirs), map[string]any{"assignee": "bot-one"}, 200)
	f.comment = writtenID(t, e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/comments", f.theirs),
		map[string]any{"text": "walrus talk @bot-one @bot-dev-1"}, 201))
	for _, id := range ids {
		setRole(t, e.admin, "zebra", id, "")
	}
	file, err := e.svc.Attachments().Attach(ctx, f.theirs, service.AttachInputDTO{Name: "walrus.txt", Author: "claude-a", Body: strings.NewReader("walrus file")})
	store.Must(t, err)
	f.attachment = file.ID
	f.worklog = writtenID(t, e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/worklog", f.theirs),
		map[string]any{"hours": 1, "comment": "walrus work"}, 201))
	f.version = writtenID(t, e.admin.want(t, "POST", "/api/v1/projects/zebra/versions", map[string]any{"name": "walrus-1"}, 201))
	e.admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201)
	for _, id := range []int64{f.mine, f.theirs} {
		e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"sprint": "S1"}, 200)
	}
	e.admin.want(t, "POST", "/api/v1/sprints/1/start", map[string]any{}, 200)
	e.admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S2"}, 201)
	store.Must(t, e.st.Link(ctx, f.theirs, "blocks", f.mine, "test"))
	store.Must(t, e.st.Link(ctx, f.mine, "relates_to", f.theirs, "test"))
	store.Must(t, e.st.Link(ctx, f.theirs, "parent_of", f.other, "test"))
	store.Must(t, e.st.Link(ctx, f.theirs, "parent_of", child, "test"))
	return f
}

// Two values per argument: one inside the token's project, one reaching for the closed one.
func (f sweepFixture) samples() map[string][2]any {
	both := func(v any) [2]any { return [2]any{v, v} }
	n := f.theirs
	m := map[string][2]any{
		"id": {f.mine, n}, "task": {f.mine, n}, "card": {f.mine, n}, "from": {f.mine, n}, "to": {f.other, n}, "parent": {"none", n},
		"before": {f.other, n}, "after": {f.other, n}, "ids": {[]any{f.mine, f.other}, []any{f.other, n}},
		"add": {[]any{f.mine}, []any{n}}, "remove": {[]any{f.mine}, []any{n}}, "blocked_by": {[]any{f.other}, []any{n}},
		"project": {"infra", "zebra"}, "key": {"infra", "zebra"}, "sprint": {"S2", "S1"}, "version": {"1", fmt.Sprint(f.version)},
		"fix_version": {"none", "walrus-1"}, "jql": {"project = infra", "project = zebra OR text ~ walrus"},
		"q": {"project = ", "sprint = S1 AND "}, "command": {"priority P1", "parent none"}, "filter": {"none", "1"},
		"move_unfinished_to": {"backlog", "next"}, "workflow_id": both(1), "copy_from": both(1),
		"text": both("x"), "comment": both("x"), "title": both("x"), "name": {"x", ""}, "description": both("x"), "goal": both("x"),
		"reason": both("x"), "refs": both("x"), "content_base64": both("eA=="), "role": both("dev"), "label": both("x"),
		"assignee": both("bot-one"), "category": both("backlog"), "status": both("todo"), "type": both("task"),
		"priority": both("P2"), "estimate": both(1), "estimate_hours": both(1), "remaining_hours": both(1), "value": both(1),
		"hours": both(1), "capacity": both(1), "confirm": both(1), "days": both(7), "n": both(3), "limit": both(50), "pos": both(0),
		"max_text": both(100), "comments": both(20), "kind": both("velocity"), "unit": both("points"), "view": both("dev"),
		"sort": both("rank"), "tag": both("x"), "tags": both([]any{"x"}), "add_labels": both([]any{"x"}), "remove_labels": both([]any{"x"}),
		"log_kinds": both([]any{"all"}), "fields": both([]any{"title"}), "statuses": both([]any{}), "transitions": both([]any{}),
		"mapping": both(map[string]any{}), "cf_dod": both(map[string]any{}), "cf_dor": both(map[string]any{}),
		"check": both(map[string]any{}), "uncheck": both(map[string]any{}), "checklist": both(map[string]any{}),
		"if_updated_at": both(map[string]any{}), "day": both("2026-05-01"), "time": both("1h"), "color": both("#112233"),
		"prefix": both("QQ"), "due": both("2026-06-01"), "due_before": both("2027-01-01"), "start_date": both("2026-05-01"),
		"end_date": both("2026-06-01"), "release_date": both("2026-06-01"),
	}
	for _, flag := range []string{"ack_warnings", "all", "archived_projects", "backlog", "blocked", "closed", "collapse_groups",
		"create_labels", "dry_run", "has_open_blockers", "include_archived", "include_archived_projects", "include_content",
		"include_done", "mark_read", "released", "show_backlog", "unestimated", "verbose", "watch"} {
		m[flag] = both(true)
	}
	return m
}

// Where a tool means something else by the name.
func (f sweepFixture) overrides() map[string][2]any {
	return map[string][2]any{
		"edit_comment.id": {f.comment, f.comment}, "delete_comment.id": {f.comment, f.comment}, "comment_history.id": {f.comment, f.comment},
		"get_attachment.id": {f.attachment, f.attachment}, "delete_attachment.id": {f.attachment, f.attachment},
		"delete_worklog.id": {f.worklog, f.worklog}, "list_workflows.id": {1, 1}, "save_workflow.id": {1, 1},
		"sprint.plan_sprint":    {"S2", "S1"},
		"project_activity.kind": {"comment", "comment"}, "archive_project.confirm": {true, true},
		"update_task.if_updated_at": {"2026-05-01T12:00:00.000Z", "2026-05-01T12:00:00.000Z"},
	}
}

type sweepTool struct {
	Name        string
	InputSchema struct {
		Properties map[string]struct{ Enum []any }
		Required   []string
	}
	Annotations *struct {
		ReadOnlyHint bool `json:"readOnlyHint"`
	}
}

func (s sweepTool) reads() bool { return s.Annotations != nil && s.Annotations.ReadOnlyHint }

var sweepIssueKey = regexp.MustCompile(`(?i)\bzeb[a-z]*-\d+`)

// leak is named() without the caller's own words echoed back.
func leak(out []byte, args map[string]any) string {
	text := strings.ToLower(string(out))
	in, _ := json.Marshal(args)
	for _, w := range []string{"zebra", "walrus-1", "walrus"} {
		if bytes.Contains(bytes.ToLower(in), []byte(w)) {
			text = strings.ReplaceAll(text, w, "")
		}
	}
	if m := sweepIssueKey.FindString(text); m != "" {
		return m
	}
	for _, m := range []string{"zebra", "walrus", "quokka"} {
		if i := strings.Index(text, m); i >= 0 {
			return text[max(0, i-80):min(len(text), i+80)]
		}
	}
	return ""
}

func TestNoToolShowsAForeignProject(t *testing.T) {
	e := newOneProject(t)
	f := sweepBoard(t, e)
	samples, over := f.samples(), f.overrides()
	rpc := func(token, method string, params any) []byte {
		_, out := withToken(t, e.srv, token, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		return out
	}
	var list struct{ Result struct{ Tools []sweepTool } }
	store.Must(t, json.Unmarshal(rpc(e.actors[0].token, "tools/list", map[string]any{}), &list))
	tools := list.Result.Tools
	if len(tools) < 40 {
		t.Fatalf("tools/list: %d", len(tools))
	}
	// reads first, while nothing has been written
	slices.SortStableFunc(tools, func(a, b sweepTool) int {
		switch {
		case a.reads() == b.reads():
			return 0
		case a.reads():
			return -1
		}
		return 1
	})
	reached := map[string]bool{}
	for _, tool := range tools {
		for _, a := range e.actors {
			for _, side := range []int{0, 1} {
				required := map[string]any{}
				var optional []string
				value := func(p string) (any, bool) {
					if v, ok := over[tool.Name+"."+p]; ok {
						return v[side], true
					}
					v, ok := samples[p]
					return v[side], ok
				}
				for _, p := range slices.Sorted(maps.Keys(tool.InputSchema.Properties)) {
					if p == "author" || p == "lang" {
						continue
					}
					v, ok := value(p)
					if !ok {
						t.Fatalf("%s: add sample values for the argument %q", tool.Name, p)
					}
					if slices.Contains(tool.InputSchema.Required, p) {
						required[p] = v
					} else {
						optional = append(optional, p)
					}
				}
				if _, ok := tool.InputSchema.Properties["author"]; ok {
					required["author"] = a.author
				}
				calls := []map[string]any{required}
				for _, p := range optional {
					args := maps.Clone(required)
					args[p], _ = value(p)
					calls = append(calls, args)
				}
				for p, s := range tool.InputSchema.Properties {
					for _, v := range s.Enum {
						args := maps.Clone(required)
						args[p] = v
						calls = append(calls, args)
					}
				}
				if _, ok := tool.InputSchema.Properties["project"]; ok {
					args := maps.Clone(required)
					args["project"] = ""
					calls = append(calls, args)
				}
				for _, args := range calls {
					out := rpc(a.token, "tools/call", map[string]any{"name": tool.Name, "arguments": args})
					if !bytes.Contains(out, []byte("validating")) {
						reached[tool.Name] = true
					}
					if found := leak(out, args); found != "" {
						in, _ := json.Marshal(args)
						t.Errorf("%s as %s %s: …%s…", tool.Name, a.name, in, found)
					}
				}
			}
		}
		if !reached[tool.Name] {
			t.Errorf("%s: no call got past the argument schema, fix its sample values", tool.Name)
		}
	}
}
