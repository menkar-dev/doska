package view

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// ignored: passed but changed nothing, so there is no need to reread the card.

type shortOut struct {
	ID        *int64   `json:"id,omitempty"` // create only
	Key       string   `json:"key"`
	Status    string   `json:"status,omitempty"`
	UpdatedAt string   `json:"updated_at,omitempty"`
	Changed   []string `json:"changed"`
	Ignored   []string `json:"ignored"`
	CommentID *int64   `json:"comment_id,omitempty"` // add_comment only
	Warnings  []string `json:"warnings,omitempty"`
}

// do not describe a change of the issue
var writeMeta = map[string]bool{
	"id": true, "ids": true, "author": true, "verbose": true, "dry_run": true, "ack_warnings": true,
	"create_labels": true, "if_updated_at": true, "reason": true,
}

func nz[T comparable](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func sortedCopy(s []string) []string {
	c := append([]string(nil), s...)
	sort.Strings(c)
	return c
}

func fieldsJSON(t *store.Task) string {
	b, _ := json.Marshal([]any{t.Fields, t.Values})
	return string(b)
}

// Fields without a comparison (comment, blocked_by) count as applied, else it would be an error.
var writeCmp = map[string]func(*store.Task) any{
	"type": func(t *store.Task) any { return t.Type }, "title": func(t *store.Task) any { return t.Title },
	"description": func(t *store.Task) any { return t.Description }, "status": func(t *store.Task) any { return t.Status },
	"category": func(t *store.Task) any { return t.Status }, "project": func(t *store.Task) any { return t.Project },
	"priority": func(t *store.Task) any { return t.Priority }, "assignee": func(t *store.Task) any { return [2]any{t.Assignee, t.AssigneeLinked} },
	"refs": func(t *store.Task) any { return t.Refs }, "due": func(t *store.Task) any { return t.Due },
	"start_date": func(t *store.Task) any { return t.Start }, "estimate": func(t *store.Task) any { return nz(t.Points) },
	"estimate_hours": func(t *store.Task) any { return nz(t.Hours) }, "value": func(t *store.Task) any { return nz(t.Value) },
	"remaining_hours": func(t *store.Task) any { return nz(t.RemainingHours) }, "fix_version": func(t *store.Task) any { return t.FixVersion },
	"sprint": func(t *store.Task) any { return fmt.Sprint(nz(t.SprintID), t.NextSprint) }, "parent": func(t *store.Task) any { return t.Parent },
	"tags":   func(t *store.Task) any { return strings.Join(sortedCopy(t.Tags), "\x00") },
	"fields": func(t *store.Task) any { return fieldsJSON(t) },
}

func init() {
	for _, k := range []string{"checklist", "check", "uncheck"} {
		writeCmp[k] = writeCmp["fields"]
	}
	for _, k := range []string{"add_labels", "remove_labels"} {
		writeCmp[k] = writeCmp["tags"]
	}
}

// also change as a side effect (a sprint moves the status)
var implicitKeys = []string{"status", "sprint", "project", "assignee", "parent", "estimate", "tags"}

// Drops null and false, with zeroAbsent also empty strings, zeros and lists (forms without omitempty).
func RequestedKeys(v any, zeroAbsent bool) []string {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	var out []string
	for k, x := range m {
		if writeMeta[k] || x == nil || x == false || (k == "comment" && strings.TrimSpace(fmt.Sprint(x)) == "") {
			continue
		}
		if zeroAbsent {
			switch y := x.(type) {
			case string:
				if y == "" {
					continue
				}
			case float64:
				if y == 0 {
					continue
				}
			case []any:
				if len(y) == 0 {
					continue
				}
			case map[string]any:
				if len(y) == 0 {
					continue
				}
			}
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func HasKey(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func shortOf(before, after *store.Task, req []string) shortOut {
	o := shortOut{Key: after.Handle(), Status: after.Status, UpdatedAt: after.UpdatedAt, Changed: []string{}, Ignored: []string{}, Warnings: after.Warnings}
	seen := map[string]bool{}
	for _, k := range req {
		f, ok := writeCmp[k]
		switch {
		case !ok:
			o.Changed = append(o.Changed, k)
		case !reflect.DeepEqual(f(before), f(after)):
			o.Changed = append(o.Changed, k)
		default:
			o.Ignored = append(o.Ignored, k)
		}
		seen[k] = true
	}
	for _, k := range implicitKeys {
		if f := writeCmp[k]; !seen[k] && !reflect.DeepEqual(f(before), f(after)) {
			o.Changed = append(o.Changed, k)
		}
	}
	return o
}

// The old priority is -1, so P0 counts as set. A nil after means created but not read back.
func ShortNew(id int64, after *store.Task, req []string) shortOut {
	if after == nil {
		return shortOut{ID: &id, Key: "#" + strconv.FormatInt(id, 10), Changed: req, Ignored: []string{}}
	}
	o := shortOf(&store.Task{Priority: -1}, after, req)
	o.ID = &after.ID
	return o
}

// nil after: the write succeeded, the read back failed
func ShortUpdate(before, after *store.Task, req []string) shortOut {
	if after == nil {
		return shortOut{Key: before.Handle(), Changed: req, Ignored: []string{}}
	}
	return shortOf(before, after, req)
}

// Parent is handled separately (json:"-")
func PatchKeys(p service.TaskPatchDTO) []string {
	keys := RequestedKeys(p, false)
	if p.Parent != nil && !HasKey(keys, "parent") {
		keys = append(keys, "parent")
	}
	if len(p.Values) > 0 && !HasKey(keys, "fields") {
		keys = append(keys, "fields")
	}
	return keys
}

// applied=false means nothing new. A read error is ignored, the write is already done.
func ShortTouch(ctx context.Context, s *store.Store, id int64, what string, applied bool) shortOut {
	o := shortOut{Key: "#" + strconv.FormatInt(id, 10), Changed: []string{}, Ignored: []string{}}
	if t, err := s.Get(ctx, id); err == nil {
		o.Key, o.Status, o.UpdatedAt = t.Handle(), t.Status, t.UpdatedAt
	}
	if applied {
		o.Changed = append(o.Changed, what)
	} else {
		o.Ignored = append(o.Ignored, what)
	}
	return o
}

func ShortBulk(ctx context.Context, s *store.Store, bi service.TaskBulkDTO, run func() (*store.BulkResult, error)) (map[string]any, error) {
	was, err := s.List(ctx, store.Filter{IDs: bi.IDs})
	if err != nil {
		return nil, err
	}
	before := make(map[int64]*store.Task, len(was))
	for _, t := range was {
		before[t.ID] = t
	}
	res, err := run()
	if err != nil {
		return nil, err
	}
	req := RequestedKeys(bi, true)
	if bi.Assignee != nil && !HasKey(req, "assignee") { // "" and 0 behind pointers are meaningful values
		req = append(req, "assignee")
	}
	if bi.Estimate != nil && !HasKey(req, "estimate") {
		req = append(req, "estimate")
	}
	tasks := make([]shortOut, 0, len(res.Tasks))
	for _, t := range res.Tasks {
		b := before[t.ID]
		if b == nil {
			b = &store.Task{Priority: -1}
		}
		o := shortOf(b, t, req)
		o.Warnings = nil
		tasks = append(tasks, o)
	}
	out := map[string]any{"count": res.Count, "tasks": tasks}
	if res.DryRun {
		out["dry_run"] = true
	}
	if len(res.Sprints) > 0 {
		out["sprints"] = res.Sprints
	}
	if len(res.Warnings) > 0 {
		out["warnings"] = res.Warnings
	}
	return out, nil
}
