package web

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

type sweepFixture struct {
	mine, other, free, queued, theirs, child, comment, attachment, worklog, version, ownVersion, quick int64
	own                                                                                                []sweepOwn
	names                                                                                              []string
}

// One record per actor and changing tool, so one call does not starve another.
type sweepOwn struct {
	read, edit, drop, attachment, worklog, version, linked int64
	sprint                                                 string
}

// Everything in "zebra" carries a word that named() looks for.
func sweepBoard(t *testing.T, e *oneProject) (f sweepFixture) {
	t.Helper()
	ctx := context.Background()
	files, err := store.NewFiles(t.TempDir(), 1<<20, 24*time.Hour)
	store.Must(t, err)
	e.st.Files = files
	f.mine, f.other = e.card(t, "infra", "mine"), e.card(t, "infra", "mine too")
	f.free, f.queued = e.card(t, "infra", "mine in the backlog"), e.card(t, "infra", "mine queued")
	f.theirs = e.card(t, "zebra", "walrus one")
	f.child = e.card(t, "zebra", "walrus child")
	ids := map[string]int64{}
	for _, name := range []string{"bot-one", "bot-dev-1"} {
		ids[name] = int64(e.count(t, fmt.Sprintf(`SELECT id FROM users WHERE author = '%s'`, name)))
		setRole(t, e.admin, "zebra", ids[name], "developer")
	}
	// Subscribed while they still had a role there.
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
	store.Must(t, e.st.Link(ctx, f.theirs, "parent_of", f.child, "test"))
	// Closing "mine too" writes into the journal of the zebra issue.
	store.Must(t, e.st.Link(ctx, f.other, "blocks", f.child, "test"))
	// Closing and reopening the zebra blocker writes into the journal of "mine".
	for _, status := range []string{"done", "in_progress"} {
		e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", f.theirs), map[string]any{"status": status}, 200)
	}
	f.ownVersion = writtenID(t, e.admin.want(t, "POST", "/api/v1/projects/infra/versions", map[string]any{"name": "1.0"}, 201))
	f.quick = writtenID(t, e.admin.want(t, "POST", "/api/v1/quick-filters",
		map[string]any{"project": "zebra", "name": "walrus filter", "jql": "text ~ walrus"}, 201))
	for _, a := range e.actors {
		made := func(tool string, args map[string]any) int64 {
			ok, text := mcpTool(t, e.srv, a.token, tool, args)
			var v struct {
				ID        int64
				CommentID int64 `json:"comment_id"`
				Worklog   struct{ ID int64 }
			}
			if err := json.Unmarshal([]byte(text), &v); !ok || err != nil || max(v.ID, v.CommentID, v.Worklog.ID) == 0 {
				t.Fatalf("%s: %s", tool, text)
			}
			return max(v.CommentID, v.ID, v.Worklog.ID)
		}
		if ok, text := mcpTool(t, e.srv, a.token, "save_filter", map[string]any{"name": "mine of " + a.author, "jql": "project = infra", "author": a.author}); !ok {
			t.Fatalf("save_filter: %s", text)
		}
		f.names = append(f.names, a.author)
		sprint := "sprint of " + a.author
		e.admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": sprint}, 201)
		linked := e.card(t, "infra", "waits for mine too")
		store.Must(t, e.st.Link(ctx, f.other, "blocks", linked, "test"))
		comment := func() int64 {
			return made("add_comment", map[string]any{"id": f.mine, "text": "x", "author": a.author})
		}
		f.own = append(f.own, sweepOwn{read: comment(), edit: comment(), drop: comment(), sprint: sprint, linked: linked,
			version:    writtenID(t, e.admin.want(t, "POST", "/api/v1/projects/infra/versions", map[string]any{"name": "1.0 of " + a.author}, 201)),
			attachment: made("attach_file", map[string]any{"task": f.mine, "name": "a.txt", "text": "x", "author": a.author}),
			worklog:    made("log_work", map[string]any{"id": f.mine, "hours": 1, "author": a.author})})
	}
	return f
}

// Two values per argument: one inside the token's project, one reaching into the closed one.
func (f sweepFixture) samples() map[string][2]any {
	both := func(v any) [2]any { return [2]any{v, v} }
	n := f.theirs
	m := map[string][2]any{
		"id": {f.mine, n}, "task": {f.mine, n}, "card": {f.mine, n}, "from": {f.mine, n}, "to": {f.other, n}, "parent": {"none", fmt.Sprint(n)},
		"before": {f.other, n}, "after": {f.other, n}, "ids": {[]any{f.mine, f.other}, []any{f.other, n}},
		"add": {[]any{f.mine}, []any{n}}, "remove": {[]any{f.mine}, []any{n}}, "blocked_by": {[]any{f.other}, []any{n}},
		"project": {"infra", "zebra"}, "key": {"infra", "zebra"}, "sprint": {"S2", "S1"},
		"version": {fmt.Sprint(f.ownVersion), fmt.Sprint(f.version)}, "fix_version": {"none", fmt.Sprint(f.version)},
		// No word of the closed project here: the whole answer is searched for them.
		"jql": {"project = infra", "project != infra"},
		"q":   {"project = ", "sprint = S1 AND "}, "command": {"priority P1", "parent none"}, "filter": {"none", "1"},
		"move_unfinished_to": {"backlog", "next"}, "workflow_id": both(1), "copy_from": both(1),
		"text": both("x"), "comment": both("x"), "title": both("x"), "name": both("x"), "description": both("x"), "goal": both("x"),
		"reason": both("x"), "refs": both("x"), "content_base64": both("eA=="), "role": both("dev"), "label": both("x"),
		"assignee": both("bot-one"), "owner": both("bot-one"), "category": both("backlog"), "mode": both("simple"), "status": both("todo"), "type": both("task"),
		"priority": both("P2"), "estimate": both(1), "estimate_hours": both(1), "remaining_hours": both(1), "value": both(1),
		"hours": both(1), "capacity": both(1), "confirm": both(1), "days": both(7), "n": both(3), "limit": both(50), "pos": both(0),
		"max_text": both(100), "comments": both(20), "kind": both("velocity"), "unit": both("points"), "view": both("dev"),
		"sort": both("rank"), "tag": both("x"), "tags": both([]any{"x"}), "add_labels": both([]any{"x"}), "remove_labels": both([]any{"x"}),
		"log_kinds": both([]any{"all"}), "fields": both([]any{"title"}), "statuses": both([]any{}), "transitions": both([]any{}),
		"mapping": both(map[string]any{}), "cf_dod": both(map[string]any{"enabled": true, "mode": "none"}),
		"cf_dor": both(map[string]any{"enabled": true, "mode": "none"}),
		"check":  both(map[string]any{}), "uncheck": both(map[string]any{}), "checklist": both(map[string]any{}),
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

func (f sweepFixture) overrides(actor int) map[string][2]any {
	o := f.own[actor]
	return map[string][2]any{
		"comment_history.id": {o.read, f.comment}, "edit_comment.id": {o.edit, f.comment}, "delete_comment.id": {o.drop, f.comment},
		"get_attachment.id": {o.attachment, f.attachment}, "delete_attachment.id": {o.attachment, f.attachment},
		"delete_worklog.id": {o.worklog, f.worklog}, "list_workflows.id": {1, 1}, "save_workflow.id": {1, 1},
		"link_tasks.type": {"blocked_by", "relates_to"}, "unlink_tasks.type": {"blocked_by", "relates_to"},
		"delete_sprint.sprint": {o.sprint, "S1"}, "unlink_tasks.from": {o.linked, f.theirs},
		"release_version.version": {fmt.Sprint(o.version), fmt.Sprint(f.version)}, "unrelease_version.version": {fmt.Sprint(o.version), fmt.Sprint(f.version)},
		"create_version.name": {"2.0 of " + f.names[actor], "x"}, "save_filter.name": {"new of " + f.names[actor], "x"},
		"archive_project.confirm": {true, true}, "project_activity.kind": {"comment", "comment"},
		"update_task.if_updated_at": {"2026-05-01T12:00:00.000Z", "2026-05-01T12:00:00.000Z"},
		"attach_file.text":          {nil, nil},
		"delete_filter.filter":      {"mine of " + f.names[actor], "1"}, "complete_sprint.sprint": {"S1", "S1"},
		"quick_filters.action": {"list", "save"}, "quick_filters.id": {0, f.quick},
		"quick_filters.jql": {"priority = P1", "priority = P1"}, "quick_filters.position": {0, 0},
		"create_task.fields": {map[string]any{}, map[string]any{}}, "update_task.fields": {map[string]any{}, map[string]any{}},
		"bulk_update.fields": {map[string]any{}, map[string]any{}},
		"move_in_backlog.id": {f.free, f.theirs}, "move_in_backlog.before": {f.queued, f.theirs}, "move_in_backlog.after": {f.queued, f.theirs},
	}
}

// Tools that refuse a call inside the token's project; the refusal has to say this.
var sweepRefused = map[string]string{
	"get_audit": "administrators only", "create_label": "administrators only", "update_label": "administrators only",
	"create_project": "administrators only", "create_workflow": "administrators only", "save_workflow": "administrators only",
	"set_project_workflow": "administrators only",
	"claim_agent":          "already names", "release_agent": "already names",
	// Sprints are shared with the closed project.
	"complete_sprint": "forbidden", "start_sprint": "already running",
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

func (e *oneProject) leak(out []byte, args map[string]any, ids ...int64) string {
	text := string(out)
	var said []string
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			if e.named(v) {
				said = append(said, v)
			}
		case int64:
			ids = slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return id == v })
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(args)
	for _, v := range said {
		text = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(v)).ReplaceAllString(text, "")
	}
	return e.foreign(text, ids...)
}

func TestNoToolShowsAForeignProject(t *testing.T) {
	e := newOneProject(t)
	f := sweepBoard(t, e)
	samples := f.samples()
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
	// Reads go first, before anything is written; archiving the own project goes last.
	rank := func(x sweepTool) int {
		switch {
		case x.reads():
			return 0
		case x.Name == "archive_project":
			return 2
		case x.Name == "unarchive_project":
			return 3
		}
		return 1
	}
	slices.SortStableFunc(tools, func(a, b sweepTool) int { return rank(a) - rank(b) })
	succeeded, refusals := map[string]bool{}, map[string][]string{} // by tool and actor
	for _, tool := range tools {
		for actor, a := range e.actors {
			who := tool.Name + " as " + a.name
			over := f.overrides(actor)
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
					if v, _ := value(p); v != nil {
						args[p] = v
					}
					calls = append(calls, args)
				}
				for p, s := range tool.InputSchema.Properties {
					for _, v := range s.Enum {
						args := maps.Clone(required)
						args[p] = v
						calls = append(calls, args)
					}
				}
				if tool.Name == "quick_filters" { // one tool, three actions
					for _, action := range []string{"list", "save", "delete"} {
						args := map[string]any{"action": action, "author": a.author, "project": []string{"infra", "zebra"}[side], "name": "x", "jql": "priority = P1"}
						if side == 1 {
							args["id"] = f.quick
						}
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
					var answer struct {
						Result *struct {
							IsError bool `json:"isError"`
						}
					}
					store.Must(t, json.Unmarshal(out, &answer))
					if strings.Contains(string(out), "validating") {
						in, _ := json.Marshal(args)
						t.Errorf("%s %s: the schema refused the sample, the tool was not reached: %.300s", who, in, out)
					}
					if strings.Contains(string(out), i18n.Tr(i18n.LangEN, "err.internal")) {
						in, _ := json.Marshal(args)
						t.Errorf("%s %s: %.300s", who, in, out)
					}
					if side == 0 {
						if answer.Result != nil && !answer.Result.IsError {
							succeeded[who] = true
						} else {
							refusals[who] = append(refusals[who], string(out))
						}
					}
					if found := e.leak(out, args, f.theirs, f.child); found != "" {
						in, _ := json.Marshal(args)
						t.Errorf("%s as %s %s: …%s…", tool.Name, a.name, in, found)
					}
				}
			}
		}
		want, expected := sweepRefused[tool.Name]
		for _, a := range e.actors {
			who := tool.Name + " as " + a.name
			switch said := refusals[who]; {
			case !expected && !succeeded[who]:
				t.Errorf("%s: no call inside the project succeeded, fix its sample values: %.300s", who, strings.Join(said, " "))
			case expected && (succeeded[who] || !slices.ContainsFunc(said, func(r string) bool { return strings.Contains(r, want) })):
				t.Errorf("%s: expected only the refusal %q: %.300s", who, want, strings.Join(said, " "))
			}
		}
	}
}
