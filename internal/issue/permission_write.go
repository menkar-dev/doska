package issue

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The service checks the caller's rights.

const maxPermName = 64

func permName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxPermName {
		return "", i18n.Invalid("err.perm.name", maxPermName)
	}
	return name, nil
}

func listOrDash(xs []string) string {
	if len(xs) == 0 {
		return "—"
	}
	return strings.Join(xs, ", ")
}

func userList(ids []int64) string {
	xs := make([]string, len(ids))
	for i, id := range ids {
		xs[i] = "#" + strconv.FormatInt(id, 10)
	}
	return listOrDash(xs)
}

func loadRole(ctx context.Context, r PermissionRepo, key string) (*Role, error) {
	x, found, err := r.Role(ctx, key)
	if err == nil && !found {
		err = i18n.NotFound("err.nf.role", key)
	}
	return x, err
}

func loadGroup(ctx context.Context, r PermissionRepo, key string) (*Group, error) {
	x, found, err := r.Group(ctx, key)
	if err == nil && !found {
		err = i18n.NotFound("err.nf.group", key)
	}
	return x, err
}

func LoadScheme(ctx context.Context, r PermissionRepo, id int64) (*PermissionScheme, error) {
	x, found, err := r.Scheme(ctx, id)
	if err == nil && !found {
		err = i18n.NotFound("err.nf.scheme", id)
	}
	return x, err
}

func CreateRole(ctx context.Context, units PermissionUnits, key, name string) (*Role, error) {
	if !ValidRoleKey(key) {
		return nil, i18n.Invalid("err.perm.key", key)
	}
	name, err := permName(name)
	if err != nil {
		return nil, err
	}
	role := &Role{Key: key, Name: name}
	return role, units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		if _, found, err := tx.Role(ctx, key); err != nil || found {
			if err == nil {
				err = i18n.Conflict("err.perm.role_exists", key)
			}
			return err
		}
		if err := tx.InsertRole(ctx, *role); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "role:"+key, Ev("au.role_created", key, name))
	})
}

func specialRefused(kind func(string, ...any) error, key string) error {
	if key == RoleKeyAuthor {
		return kind("err.perm.role_author")
	}
	return kind("err.perm.role_assignee")
}

func RenameRole(ctx context.Context, units PermissionUnits, key, name string) (*Role, error) {
	if specialRole(key) {
		return nil, specialRefused(i18n.Conflict, key)
	}
	name, err := permName(name)
	if err != nil {
		return nil, err
	}
	var out *Role
	err = units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		old, err := loadRole(ctx, tx, key)
		if err != nil {
			return err
		}
		out = &Role{Key: key, Name: name}
		if old.Name == name {
			return nil
		}
		if err := tx.RenameRole(ctx, key, name); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "role:"+key, Ev("au.role_renamed", key, old.Name, name))
	})
	return out, err
}

// Can be renamed but not deleted: the migration of members and the default scheme rely on them.
var BuiltinRoles = []string{RoleKeyAdministrator, RoleKeyDeveloper, RoleKeyReporter, RoleKeyViewer}

// A role granted in a scheme or to a member cannot be deleted either.
func DeleteRole(ctx context.Context, units PermissionUnits, key string) error {
	if specialRole(key) {
		return specialRefused(i18n.Conflict, key)
	}
	if slices.Contains(BuiltinRoles, key) {
		return i18n.Conflict("err.perm.role_builtin", key)
	}
	return units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		old, err := loadRole(ctx, tx, key)
		if err != nil {
			return err
		}
		used, err := tx.RoleInUse(ctx, key)
		if err != nil {
			return err
		}
		if used {
			return i18n.Conflict("err.perm.role_in_use", key)
		}
		if err := tx.DeleteRole(ctx, key); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "role:"+key, Ev("au.role_deleted", key, old.Name))
	})
}

func normUsers(ctx context.Context, r PermissionRepo, ids []int64) ([]int64, error) {
	out := slices.Clone(ids)
	slices.Sort(out)
	out = slices.Compact(out)
	missing, err := r.MissingUsers(ctx, out)
	if err == nil && len(missing) > 0 {
		err = i18n.NotFound("err.nf.user_id", missing[0])
	}
	return out, err
}

func CreateGroup(ctx context.Context, units PermissionUnits, key, name string, members []int64) (*Group, error) {
	if !ValidRoleKey(key) {
		return nil, i18n.Invalid("err.perm.key", key)
	}
	name, err := permName(name)
	if err != nil {
		return nil, err
	}
	g := &Group{Key: key, Name: name}
	return g, units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		if _, found, err := tx.Group(ctx, key); err != nil || found {
			if err == nil {
				err = i18n.Conflict("err.perm.group_exists", key)
			}
			return err
		}
		if g.Members, err = normUsers(ctx, tx, members); err != nil {
			return err
		}
		if err := tx.InsertGroup(ctx, key, name); err != nil {
			return err
		}
		if err := tx.SetGroupMembers(ctx, key, g.Members); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "group:"+key, Ev("au.group_created", key, name, userList(g.Members)))
	})
}

// nil leaves a field unchanged; Members is the whole new list.
type GroupPatch struct {
	Name    *string
	Members *[]int64
	IfSeen  *GroupSeen
}

func UpdateGroup(ctx context.Context, units PermissionUnits, key string, p GroupPatch) (*Group, error) {
	var out *Group
	err := units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		old, err := loadGroup(ctx, tx, key)
		if err != nil {
			return err
		}
		if err := checkGroupSeen(ctx, tx, p, old); err != nil {
			return err
		}
		g := *old
		who, subj := AuditWho(ctx), "group:"+key
		if p.Name != nil {
			if g.Name, err = permName(*p.Name); err != nil {
				return err
			}
			if g.Name != old.Name {
				if err := tx.RenameGroup(ctx, key, g.Name); err != nil {
					return err
				}
				if err := w.Audit(ctx, who, subj, Ev("au.group_renamed", key, old.Name, g.Name)); err != nil {
					return err
				}
			}
		}
		if p.Members != nil {
			if g.Members, err = normUsers(ctx, tx, *p.Members); err != nil {
				return err
			}
			if !slices.Equal(g.Members, old.Members) {
				if err := tx.SetGroupMembers(ctx, key, g.Members); err != nil {
					return err
				}
				if err := w.Audit(ctx, who, subj, Ev("au.group_members", key, userList(old.Members), userList(g.Members))); err != nil {
					return err
				}
			}
		}
		out = &g
		return nil
	})
	return out, err
}

func DeleteGroup(ctx context.Context, units PermissionUnits, key string) error {
	return units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		old, err := loadGroup(ctx, tx, key)
		if err != nil {
			return err
		}
		used, err := tx.GroupInUse(ctx, key)
		if err != nil {
			return err
		}
		if used {
			return i18n.Conflict("err.perm.group_in_use", key)
		}
		if err := tx.DeleteGroup(ctx, key); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "group:"+key, Ev("au.group_deleted", key, old.Name, userList(old.Members)))
	})
}

// Maps each permission to its sorted roles, without empty ones.
func normGrants(ctx context.Context, r PermissionRepo, in map[string][]string) (map[string][]string, error) {
	out := map[string][]string{}
	for perm, roles := range in {
		if !ValidPermission(perm) {
			return nil, i18n.Invalid("err.perm.unknown", perm)
		}
		rs := slices.Clone(roles)
		slices.Sort(rs)
		rs = slices.Compact(rs)
		for _, k := range rs {
			if _, err := loadRole(ctx, r, k); err != nil {
				return nil, err
			}
			if specialRole(k) && !slices.Contains(OwnPermissions, perm) {
				if k == RoleKeyAuthor {
					return nil, i18n.Invalid("err.perm.author_perm", perm)
				}
				return nil, i18n.Invalid("err.perm.assignee_perm", perm)
			}
		}
		if len(rs) > 0 {
			out[perm] = rs
		}
	}
	return out, nil
}

func grantsText(g map[string][]string) string {
	var xs []string
	for _, p := range Permissions {
		if len(g[p]) > 0 {
			xs = append(xs, p+": "+strings.Join(g[p], ", "))
		}
	}
	if len(xs) == 0 {
		return "—"
	}
	return strings.Join(xs, "; ")
}

func CreateScheme(ctx context.Context, units PermissionUnits, name string, grants map[string][]string) (*PermissionScheme, error) {
	name, err := permName(name)
	if err != nil {
		return nil, err
	}
	s := &PermissionScheme{Name: name}
	return s, units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		if s.Grants, err = normGrants(ctx, tx, grants); err != nil {
			return err
		}
		if err := schemeNameFree(ctx, tx, 0, name); err != nil {
			return err
		}
		if s.ID, err = tx.InsertScheme(ctx, name); err != nil {
			return err
		}
		if err := tx.SetSchemeGrants(ctx, s.ID, s.Grants); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), schemeSubject(s.ID), Ev("au.scheme_created", name, grantsText(s.Grants)))
	})
}

func schemeNameFree(ctx context.Context, r PermissionRepo, id int64, name string) error {
	all, err := r.Schemes(ctx)
	if err != nil {
		return err
	}
	for _, x := range all {
		if x.ID != id && strings.EqualFold(x.Name, name) {
			return i18n.Conflict("err.perm.scheme_exists", name)
		}
	}
	return nil
}

func schemeSubject(id int64) string { return fmt.Sprintf("scheme:%d", id) }

// Default cannot be unset, only moved to another scheme.
type SchemePatch struct {
	Name    *string
	Default *bool
	Grants  map[string][]string
	IfSeen  *SchemeSeen
}

func UpdateScheme(ctx context.Context, units PermissionUnits, id int64, p SchemePatch) (*PermissionScheme, error) {
	var out *PermissionScheme
	err := units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		old, err := LoadScheme(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := checkSchemeSeen(ctx, tx, p, old); err != nil {
			return err
		}
		s := *old
		who, subj := AuditWho(ctx), schemeSubject(id)
		if p.Name != nil {
			if s.Name, err = permName(*p.Name); err != nil {
				return err
			}
			if s.Name != old.Name {
				if err := schemeNameFree(ctx, tx, id, s.Name); err != nil {
					return err
				}
				if err := tx.RenameScheme(ctx, id, s.Name); err != nil {
					return err
				}
				if err := w.Audit(ctx, who, subj, Ev("au.scheme_renamed", old.Name, s.Name)); err != nil {
					return err
				}
			}
		}
		if p.Default != nil && *p.Default != old.Default {
			if !*p.Default {
				return i18n.Conflict("err.perm.scheme_default_needed")
			}
			prev := "—"
			all, err := tx.Schemes(ctx)
			if err != nil {
				return err
			}
			for _, x := range all {
				if x.Default {
					prev = x.Name
				}
			}
			if err := tx.MakeDefaultScheme(ctx, id); err != nil {
				return err
			}
			s.Default = true
			if err := w.Audit(ctx, who, subj, Ev("au.scheme_default", prev, s.Name)); err != nil {
				return err
			}
		}
		if p.Grants != nil {
			if s.Grants, err = normGrants(ctx, tx, p.Grants); err != nil {
				return err
			}
			changed := false
			for _, perm := range Permissions {
				if slices.Equal(old.Grants[perm], s.Grants[perm]) {
					continue
				}
				changed = true
				if err := w.Audit(ctx, who, subj, Ev("au.scheme_grant", s.Name, perm, listOrDash(old.Grants[perm]), listOrDash(s.Grants[perm]))); err != nil {
					return err
				}
			}
			if changed {
				if err := tx.SetSchemeGrants(ctx, id, s.Grants); err != nil {
					return err
				}
			}
		}
		out = &s
		return nil
	})
	return out, err
}

func DeleteScheme(ctx context.Context, units PermissionUnits, id int64) error {
	return units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		old, err := LoadScheme(ctx, tx, id)
		if err != nil {
			return err
		}
		used, err := tx.SchemeInUse(ctx, id)
		if err != nil {
			return err
		}
		if used || old.Default {
			return i18n.Conflict("err.perm.scheme_in_use", old.Name)
		}
		if err := tx.DeleteScheme(ctx, id); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), schemeSubject(id), Ev("au.scheme_deleted", old.Name, grantsText(old.Grants)))
	})
}

func loadProjectScheme(ctx context.Context, r PermissionRepo, project string) (int64, error) {
	id, found, err := r.ProjectScheme(ctx, project)
	if err == nil && !found {
		err = i18n.NotFound("err.nf.project", project)
	}
	return id, err
}

func schemeLabel(ctx context.Context, r PermissionRepo, id int64) (string, error) {
	if id == 0 {
		return "(default)", nil
	}
	s, err := LoadScheme(ctx, r, id)
	if err != nil {
		return "", err
	}
	return s.Name, nil
}

// preview is the stamp of PreviewProjectScheme that the person confirmed; empty skips the check.
func SetProjectScheme(ctx context.Context, units PermissionUnits, project string, id int64, seen *ProjectSchemeSeen, preview string) error {
	if err := seenPair(seen != nil, seen != nil && seen.Scheme != nil, "scheme"); err != nil {
		return err
	}
	return units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		old, err := loadProjectScheme(ctx, tx, project)
		if err != nil {
			return err
		}
		to, err := schemeLabel(ctx, tx, id)
		if err != nil || old == id {
			return err
		}
		if err := checkProjectSchemeSeen(ctx, tx, seen, old); err != nil {
			return err
		}
		if err := checkPreview(ctx, tx, project, schemeChange(id), preview); err != nil {
			return err
		}
		from, err := schemeLabel(ctx, tx, old)
		if err != nil {
			return err
		}
		if err := tx.SetProjectScheme(ctx, project, id); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "project:"+project, Ev("au.project_scheme", project, from, to))
	})
}

// Normalises Subject and refuses an unknown member or role.
func normMember(ctx context.Context, r PermissionRepo, m *ProjectMember) error {
	switch m.SubjectKind {
	case SubjectUser:
		id, err := strconv.ParseInt(m.Subject, 10, 64)
		if err != nil {
			return i18n.Invalid("err.users.bad_number", m.Subject)
		}
		if _, err := normUsers(ctx, r, []int64{id}); err != nil {
			return err
		}
		m.Subject = strconv.FormatInt(id, 10)
	case SubjectGroup:
		if _, err := loadGroup(ctx, r, m.Subject); err != nil {
			return err
		}
	default:
		return i18n.Invalid("err.perm.subject_kind", m.SubjectKind)
	}
	if specialRole(m.Role) {
		return specialRefused(i18n.Invalid, m.Role)
	}
	if m.Role != "" {
		if _, err := loadRole(ctx, r, m.Role); err != nil {
			return err
		}
	}
	return nil
}

func memberRole(ctx context.Context, r PermissionRepo, m ProjectMember) (string, error) {
	members, err := r.ProjectMembers(ctx, m.Project)
	for _, x := range members {
		if x.SubjectKind == m.SubjectKind && x.Subject == m.Subject {
			return x.Role, err
		}
	}
	return "", err
}

// An empty role removes the membership; nil seen skips the comparison.
func SetProjectMember(ctx context.Context, units PermissionUnits, m ProjectMember, seen *MemberSeen, preview string) error {
	if err := seenPair(seen != nil, seen != nil && seen.Role != nil, "role"); err != nil {
		return err
	}
	return units.Write(ctx, func(w PermissionUnit) error {
		tx := w.PermissionTx()
		if _, err := loadProjectScheme(ctx, tx, m.Project); err != nil {
			return err
		}
		if err := normMember(ctx, tx, &m); err != nil {
			return err
		}
		old, err := memberRole(ctx, tx, m)
		if err != nil || old == m.Role {
			return err
		}
		if err := checkMemberSeen(ctx, tx, seen, m, old); err != nil {
			return err
		}
		if err := checkPreview(ctx, tx, m.Project, roleChange(m), preview); err != nil {
			return err
		}
		if err := tx.SetProjectMember(ctx, m); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), "project:"+m.Project,
			Ev("au.project_role", m.Project, m.SubjectKind, m.Subject, dashIfEmpty(old), dashIfEmpty(m.Role)))
	})
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
