package issue

import (
	"regexp"
	"slices"
	"strconv"
)

// Словарь прав фиксирован (код проверяет их по имени), а что может роль — строки scheme_grants.

const (
	PermBrowse        = "browse"
	PermCreate        = "create"
	PermEdit          = "edit"
	PermAssign        = "assign"
	PermTake          = "take"
	PermPlan          = "plan"
	PermTransition    = "transition"
	PermComment       = "comment"
	PermDelete        = "delete"
	PermManageSprints = "manage_sprints"
	PermAdminister    = "administer"
)

var Permissions = []string{PermBrowse, PermCreate, PermEdit, PermAssign, PermTake, PermPlan, PermTransition, PermComment, PermDelete, PermManageSprints, PermAdminister}

func ValidPermission(p string) bool { return slices.Contains(Permissions, p) }

const (
	SubjectUser  = "user"
	SubjectGroup = "group"
)

const (
	RoleKeyAdministrator = "administrator"
	RoleKeyDeveloper     = "developer"
	RoleKeyViewer        = "viewer"
	RoleKeyContributor   = "contributor"
	RoleKeyReporter      = "reporter"
)

// Not roles anyone holds: their grants act for the assignee or the author of an issue, on that issue only.
const (
	RoleKeyAssignee = "@assignee"
	RoleKeyAuthor   = "@author"
)

// OwnPermissions are the rights that concern one issue; @assignee and @author get no other.
var OwnPermissions = []string{PermEdit, PermTake, PermPlan, PermTransition, PermComment}

func specialRole(k string) bool { return k == RoleKeyAssignee || k == RoleKeyAuthor }

// Задачи без проекта видит каждый действующий пользователь.
const NoProject = ""

var keyRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

func ValidRoleKey(k string) bool { return keyRe.MatchString(k) }

type Role struct {
	Key  string
	Name string
}

type Group struct {
	Key     string
	Name    string
	Members []int64
}

type PermissionScheme struct {
	ID      int64
	Name    string
	Default bool
	Grants  map[string][]string
}

type ProjectMember struct {
	Project     string
	SubjectKind string
	Subject     string
	Role        string
}

type RightsFacts struct {
	Admin         bool // глобальный admin или owner
	Disabled      bool
	Members       []ProjectMember
	Projects      map[string]int64
	DefaultScheme int64
	Grants        map[int64]map[string][]string
}

type Rights struct {
	admin    bool
	disabled bool
	perms    map[string]map[string]bool
	own      map[string]map[string]bool // what @assignee adds on an issue assigned to one
	authored map[string]map[string]bool // what @author adds on an issue one created
	projects []string
}

func ComputeRights(f RightsFacts) *Rights {
	r := &Rights{admin: f.Admin && !f.Disabled, disabled: f.Disabled, perms: map[string]map[string]bool{}, own: map[string]map[string]bool{}, authored: map[string]map[string]bool{}}
	for p := range f.Projects {
		r.projects = append(r.projects, p)
	}
	slices.Sort(r.projects)
	if r.disabled || r.admin {
		return r
	}
	for project, scheme := range f.Projects {
		if scheme == 0 {
			scheme = f.DefaultScheme
		}
		addOwn(r.own, project, f.Grants[scheme][RoleKeyAssignee])
		addOwn(r.authored, project, f.Grants[scheme][RoleKeyAuthor])
	}
	for _, m := range f.Members {
		scheme, ok := f.Projects[m.Project]
		if !ok {
			continue
		}
		if scheme == 0 {
			scheme = f.DefaultScheme
		}
		for _, p := range f.Grants[scheme][m.Role] {
			if r.perms[m.Project] == nil {
				r.perms[m.Project] = map[string]bool{}
			}
			r.perms[m.Project][p] = true
			// whoever may assign anyone may take and drop too
			if p == PermAssign {
				r.perms[m.Project][PermTake] = true
			}
		}
	}
	return r
}

func addOwn(to map[string]map[string]bool, project string, grants []string) {
	for _, p := range grants {
		if !slices.Contains(OwnPermissions, p) {
			continue
		}
		if to[project] == nil {
			to[project] = map[string]bool{}
		}
		to[project][p] = true
	}
}

// Без browse остальные права в проекте не действуют.
func (r *Rights) Can(perm, project string) bool {
	switch {
	case r == nil || r.disabled || !ValidPermission(perm):
		return false
	case r.admin:
		return true
	case project == NoProject:
		return perm == PermBrowse
	}
	return r.perms[project][PermBrowse] && r.perms[project][perm]
}

// Own is what @assignee gives on an issue of project; Can stays the answer for any issue of it.
func (r *Rights) Own(perm, project string) bool {
	return r != nil && !r.disabled && r.perms[project][PermBrowse] && r.own[project][perm]
}

// Authored is what @author gives on an issue of project: only to those who may create issues there.
func (r *Rights) Authored(perm, project string) bool {
	return r != nil && r.Can(PermCreate, project) && r.authored[project][perm]
}

// OwnAnywhere asks about @assignee only: whoever @author serves may create, so is never read-only.
func (r *Rights) OwnAnywhere() bool {
	return r != nil && slices.ContainsFunc(r.projects, func(p string) bool {
		return slices.ContainsFunc(OwnPermissions, func(perm string) bool { return r.Own(perm, p) })
	})
}

// Отключённому — пусто.
func (r *Rights) VisibleProjects() map[string]bool {
	out := map[string]bool{}
	if r == nil || r.disabled {
		return out
	}
	out[NoProject] = true
	for _, p := range r.projects {
		if r.Can(PermBrowse, p) {
			out[p] = true
		}
	}
	return out
}

func (r *Rights) SeesAll() bool {
	if r == nil || r.disabled {
		return false
	}
	for _, p := range r.projects {
		if !r.Can(PermBrowse, p) {
			return false
		}
	}
	return true
}

func (r *Rights) Anywhere(perm string) bool {
	if r.Admin() {
		return true
	}
	for _, p := range r.projects {
		if r.Can(perm, p) {
			return true
		}
	}
	return false
}

func (r *Rights) Admin() bool { return r != nil && r.admin }

type ProjectViewer struct {
	User  *User
	Admin bool
	Roles []string
}

// Учитывает и роли групп.
func ProjectViewers(users []*User, members []*ProjectMember, groups []*Group, grants map[string][]string) []ProjectViewer {
	byUser := map[int64][]string{}
	add := func(id int64, role string) {
		if slices.Contains(grants[PermBrowse], role) && !slices.Contains(byUser[id], role) {
			byUser[id] = append(byUser[id], role)
		}
	}
	for _, m := range members {
		if m.SubjectKind == SubjectUser {
			if id, err := strconv.ParseInt(m.Subject, 10, 64); err == nil {
				add(id, m.Role)
			}
			continue
		}
		for _, g := range groups {
			if g.Key == m.Subject {
				for _, id := range g.Members {
					add(id, m.Role)
				}
			}
		}
	}
	var out []ProjectViewer
	for _, u := range users {
		admin := u.IsAdmin()
		if !u.Disabled && (admin || len(byUser[u.ID]) > 0) {
			out = append(out, ProjectViewer{User: u, Admin: admin, Roles: byUser[u.ID]})
		}
	}
	return out
}
