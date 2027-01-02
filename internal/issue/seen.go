package issue

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// An empty seen skips the check.
func CheckSeen(seen, now map[string]string) error {
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	for _, k := range slices.Sorted(maps.Keys(seen)) {
		v, ok := now[k]
		if !ok {
			return i18n.Invalid("err.body.unknown_field", "if_seen."+k)
		}
		if norm(v) != norm(seen[k]) {
			return i18n.Conflict("err.conflict.seen", k)
		}
	}
	return nil
}

type SeenError struct {
	*i18n.MsgError
	Changes []i18n.M
	Now     *workflow.Workflow // the editor replays its change onto it
}

func (e *SeenError) Code() string { return "err.conflict.seen" }

func seenErr(changes []i18n.M, now *workflow.Workflow) error {
	if len(changes) == 0 {
		return nil
	}
	return &SeenError{MsgError: i18n.NewMsg(i18n.ErrConflict, "err.conflict.seen_changes", []any{joinWith("; ", changes...)}), Changes: changes, Now: now}
}

// Nothing to compare with is a client error.
func seenPair(edited, seen bool, field string) error {
	if edited && !seen {
		return i18n.Invalid("err.body.seen_missing", "if_seen."+field)
	}
	return nil
}

type permTitle string

func (p permTitle) Text(lang string) string { return i18n.Tr(lang, "perm."+string(p)) }

const seenMost = 10

// A long list is cut off with the number of the rest.
type seenList []string

func (l seenList) Text(lang string) string {
	if len(l) <= seenMost {
		return strings.Join(l, ", ")
	}
	return i18n.Tr(lang, "ev.seen_more", strings.Join(l[:seenMost], ", "), len(l)-seenMost)
}

func setDiff[T comparable](seen, now []T) (gone, added []T) {
	for _, x := range seen {
		if !slices.Contains(now, x) && !slices.Contains(gone, x) {
			gone = append(gone, x)
		}
	}
	for _, x := range now {
		if !slices.Contains(seen, x) {
			added = append(added, x)
		}
	}
	return gone, added
}

func names[T comparable](xs []T, name func(T) string) seenList {
	out := make(seenList, len(xs))
	for i, x := range xs {
		out[i] = name(x)
	}
	return out
}

// nil skips the field
type GroupSeen struct {
	Name    *string
	Members *[]int64
}

func checkGroupSeen(ctx context.Context, r PermissionRepo, p GroupPatch, now *Group) error {
	seen := p.IfSeen
	if seen == nil {
		return nil
	}
	if err := cmp.Or(seenPair(p.Name != nil, seen.Name != nil, "name"), seenPair(p.Members != nil, seen.Members != nil, "members")); err != nil {
		return err
	}
	var ch []i18n.M
	if seen.Name != nil && strings.TrimSpace(*seen.Name) != now.Name {
		ch = append(ch, Ev("ev.name_change", *seen.Name, now.Name))
	}
	if seen.Members != nil {
		gone, added := setDiff(*seen.Members, now.Members)
		// The numbers come from the request body, so there can be any number of them.
		authors, err := r.UserAuthors(ctx, slices.Concat(gone[:min(len(gone), seenMost)], added[:min(len(added), seenMost)]))
		if err != nil {
			return err
		}
		login := func(id int64) string {
			if a := authors[id]; a != "" {
				return a
			}
			return "#" + strconv.FormatInt(id, 10)
		}
		if len(gone) > 0 {
			ch = append(ch, Ev("ev.seen_members_removed", names(gone, login)))
		}
		if len(added) > 0 {
			ch = append(ch, Ev("ev.seen_members_added", names(added, login)))
		}
	}
	return seenErr(ch, nil)
}

// Default is the number of the scheme that was the default; nil skips it.
type SchemeSeen struct {
	Name    *string
	Default *int64
	Grants  map[string][]string
}

func checkSchemeSeen(ctx context.Context, r PermissionRepo, p SchemePatch, now *PermissionScheme) error {
	seen := p.IfSeen
	if seen == nil {
		return nil
	}
	if err := cmp.Or(seenPair(p.Name != nil, seen.Name != nil, "name"), seenPair(p.Default != nil, seen.Default != nil, "default_scheme"),
		seenPair(p.Grants != nil, seen.Grants != nil, "grants")); err != nil {
		return err
	}
	var ch []i18n.M
	if seen.Name != nil && strings.TrimSpace(*seen.Name) != now.Name {
		ch = append(ch, Ev("ev.name_change", *seen.Name, now.Name))
	}
	if seen.Default != nil && !now.Default {
		all, err := r.Schemes(ctx)
		if err != nil {
			return err
		}
		if def := defaultScheme(all); def != *seen.Default {
			ch = append(ch, Ev("ev.seen_default_scheme", schemeTitle(all, *seen.Default), schemeTitle(all, def)))
		}
	}
	if seen.Grants != nil {
		for p := range seen.Grants {
			if !ValidPermission(p) {
				return i18n.Invalid("err.perm.unknown", p)
			}
		}
		roles, err := r.Roles(ctx)
		if err != nil {
			return err
		}
		title := func(key string) string {
			for _, x := range roles {
				if x.Key == key {
					return x.Name
				}
			}
			return key
		}
		for _, p := range Permissions {
			gone, added := setDiff(seen.Grants[p], now.Grants[p])
			if len(gone) > 0 {
				ch = append(ch, Ev("ev.seen_grant_removed", permTitle(p), names(gone, title)))
			}
			if len(added) > 0 {
				ch = append(ch, Ev("ev.seen_grant_added", permTitle(p), names(added, title)))
			}
		}
	}
	return seenErr(ch, nil)
}

func defaultScheme(all []*PermissionScheme) int64 {
	for _, s := range all {
		if s.Default {
			return s.ID
		}
	}
	return 0
}

type byDefault string

func (s byDefault) Text(lang string) string { return i18n.Tr(lang, "ppl.scheme_default", string(s)) }

// 0 is the default scheme; a deleted one is named by number.
func schemeTitle(all []*PermissionScheme, id int64) any {
	find := func(id int64) string {
		for _, s := range all {
			if s.ID == id {
				return s.Name
			}
		}
		return "#" + strconv.FormatInt(id, 10)
	}
	if id == 0 {
		return byDefault(find(defaultScheme(all)))
	}
	return find(id)
}

type ProjectSchemeSeen struct{ Scheme *int64 }

func checkProjectSchemeSeen(ctx context.Context, r PermissionRepo, seen *ProjectSchemeSeen, now int64) error {
	if seen == nil || *seen.Scheme == now {
		return nil
	}
	all, err := r.Schemes(ctx)
	if err != nil {
		return err
	}
	return seenErr([]i18n.M{Ev("ev.seen_project_scheme", schemeTitle(all, *seen.Scheme), schemeTitle(all, now))}, nil)
}

// empty: was not in the project
type MemberSeen struct{ Role *string }

// A member removed while still listed on the client: a role change must not turn into an addition.
func checkMemberSeen(ctx context.Context, r PermissionRepo, seen *MemberSeen, m ProjectMember, now string) error {
	if seen == nil || *seen.Role == now {
		return nil
	}
	who := m.Subject
	if m.SubjectKind == SubjectGroup {
		g, err := loadGroup(ctx, r, m.Subject)
		if err != nil {
			return err
		}
		who = g.Name
	} else if id, err := strconv.ParseInt(m.Subject, 10, 64); err == nil {
		authors, err := r.UserAuthors(ctx, []int64{id})
		if err != nil {
			return err
		}
		who = authors[id]
	}
	roles, err := r.Roles(ctx)
	if err != nil {
		return err
	}
	title := func(key string) string {
		for _, x := range roles {
			if x.Key == key {
				return x.Name
			}
		}
		return key
	}
	ch := Ev("ev.seen_member_role", who, title(*seen.Role), title(now))
	switch {
	case now == "":
		ch = Ev("ev.seen_member_gone", who)
	case *seen.Role == "":
		ch = Ev("ev.seen_member_in", who, title(now))
	}
	return seenErr([]i18n.M{ch}, nil)
}

// The workflow is written whole, so all three fields are needed.
type WorkflowSeen struct {
	Name        *string
	Statuses    *[]workflow.WStatus
	Transitions *[]workflow.Transition
}

func checkWorkflowSeen(seen *WorkflowSeen, now *workflow.Workflow) error {
	if seen == nil {
		return nil
	}
	if err := cmp.Or(seenPair(true, seen.Name != nil, "name"), seenPair(true, seen.Statuses != nil, "statuses"),
		seenPair(true, seen.Transitions != nil, "transitions")); err != nil {
		return err
	}
	was := *now
	was.Name, was.Statuses, was.Transitions = strings.TrimSpace(*seen.Name), *seen.Statuses, *seen.Transitions
	var ren []StatusRename
	for _, st := range was.Statuses {
		for _, x := range now.Statuses {
			if st.ID != 0 && x.ID == st.ID && x.Key != st.Key {
				ren = append(ren, StatusRename{ID: st.ID, From: st.Key, To: x.Key})
			}
		}
	}
	return seenErr(workflowChanges(withRenames(&was, ren), now, ren), now)
}

// The status keys in was are already current.
func workflowChanges(was, now *workflow.Workflow, ren []StatusRename) []i18n.M {
	// The log writes transitions as "was, now" lists.
	ch := append(renameEvents(now.ID, ren), diffWorkflow(was, &WorkflowInput{Name: now.Name, Statuses: now.Statuses, Transitions: was.Transitions})...)
	for _, st := range now.Statuses {
		old := was.Status(st.Key)
		if old == nil {
			continue
		}
		if old.ID != 0 && old.ID != st.ID {
			ch = append(ch, Ev("au.wf_status_removed", st.Key, old.Label), Ev("au.wf_status_added", st.Key, st.Label, Cat(st.Category)))
		}
		if old.WaitsOwner != st.WaitsOwner {
			ch = append(ch, Ev("ev.seen_waits_owner", st.Label, yesNo(old.WaitsOwner), yesNo(st.WaitsOwner)))
		}
	}
	title := func(t workflow.Transition) string {
		label := func(key string) string {
			for _, w := range []*workflow.Workflow{now, was} {
				if st := w.Status(key); st != nil {
					return st.Label
				}
			}
			return key
		}
		return label(t.From) + " → " + label(t.To)
	}
	gone, added := setDiff(was.Transitions, now.Transitions)
	if len(gone) > 0 {
		ch = append(ch, Ev("ev.seen_transitions_removed", names(gone, title)))
	}
	if len(added) > 0 {
		ch = append(ch, Ev("ev.seen_transitions_added", names(added, title)))
	}
	return ch
}
