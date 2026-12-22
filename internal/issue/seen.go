package issue

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// CheckSeen сверяет значения полей, которые видел клиент (if_seen), с нынешними: поле изменили после того, как
// правку открыли, — отказ, а не молчаливая перезапись. Пустой seen — без проверки.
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

// SeenError — отказ по if_seen для настроек: Changes — что изменили другие после того, как правку открыли.
type SeenError struct {
	*i18n.MsgError
	Changes []i18n.M
	Now     *workflow.Workflow // нынешний процесс: редактор повторяет правку относительно него
}

// Code — тот же, что у отказа по одному полю: клиенту разбирать один случай.
func (e *SeenError) Code() string { return "err.conflict.seen" }

func seenErr(changes []i18n.M, now *workflow.Workflow) error {
	if len(changes) == 0 {
		return nil
	}
	return &SeenError{MsgError: i18n.NewMsg(i18n.ErrConflict, "err.conflict.seen_changes", []any{joinWith("; ", changes...)}), Changes: changes, Now: now}
}

// permTitle — название права на языке читателя.
type permTitle string

func (p permTitle) Text(lang string) string { return i18n.Tr(lang, "perm."+string(p)) }

// seenList — перечень для отказа: длинный обрывается числом остальных.
type seenList []string

func (l seenList) Text(lang string) string {
	const most = 10
	if len(l) <= most {
		return strings.Join(l, ", ")
	}
	return i18n.Tr(lang, "ev.seen_more", strings.Join(l[:most], ", "), len(l)-most)
}

// setDiff — чего в now нет из seen и что в нём новое.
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

// GroupSeen — группа, какой её видел клиент; nil — поле не сверяется.
type GroupSeen struct {
	Name    *string
	Members *[]int64
}

func checkGroupSeen(ctx context.Context, r PermissionRepo, seen *GroupSeen, now *Group) error {
	if seen == nil {
		return nil
	}
	var ch []i18n.M
	if seen.Name != nil && strings.TrimSpace(*seen.Name) != now.Name {
		ch = append(ch, Ev("ev.name_change", *seen.Name, now.Name))
	}
	if seen.Members != nil {
		gone, added := setDiff(*seen.Members, now.Members)
		authors, err := r.UserAuthors(ctx, slices.Concat(gone, added))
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

// SchemeSeen — схема прав, какой её видел клиент; nil — поле не сверяется.
type SchemeSeen struct {
	Name   *string
	Grants map[string][]string
}

func checkSchemeSeen(ctx context.Context, r PermissionRepo, seen *SchemeSeen, now *PermissionScheme) error {
	if seen == nil {
		return nil
	}
	var ch []i18n.M
	if seen.Name != nil && strings.TrimSpace(*seen.Name) != now.Name {
		ch = append(ch, Ev("ev.name_change", *seen.Name, now.Name))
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

// WorkflowSeen — процесс, каким его видел клиент; nil — поле не сверяется.
type WorkflowSeen struct {
	Name        *string
	Statuses    *[]workflow.WStatus
	Transitions *[]workflow.Transition
}

func checkWorkflowSeen(seen *WorkflowSeen, now *workflow.Workflow) error {
	if seen == nil {
		return nil
	}
	was := *now
	if seen.Name != nil {
		was.Name = strings.TrimSpace(*seen.Name)
	}
	if seen.Statuses != nil {
		was.Statuses = *seen.Statuses
	}
	if seen.Transitions != nil {
		was.Transitions = *seen.Transitions
	}
	var ren []StatusRename
	for _, st := range was.Statuses {
		for _, x := range now.Statuses {
			if st.ID != 0 && x.ID == st.ID && x.Key != st.Key {
				ren = append(ren, StatusRename{ID: st.ID, From: st.Key, To: x.Key})
			}
		}
	}
	old := *withRenames(&was, ren)
	if seen.Transitions == nil {
		old.Transitions = now.Transitions
	}
	return seenErr(workflowChanges(&old, now, ren), now)
}

// workflowChanges — чем now отличается от was (ключи статусов в was уже нынешние, ren — их переименования).
func workflowChanges(was, now *workflow.Workflow, ren []StatusRename) []i18n.M {
	// Переходы — своими строками: журнал пишет их списками «было → стало».
	ch := append(renameEvents(now.ID, ren), diffWorkflow(was, &WorkflowInput{Name: now.Name, Statuses: now.Statuses, Transitions: was.Transitions})...)
	for _, st := range now.Statuses {
		old := was.Status(st.Key)
		if old == nil {
			continue
		}
		if old.ID != 0 && old.ID != st.ID { // удалили и завели заново под тем же ключом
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
