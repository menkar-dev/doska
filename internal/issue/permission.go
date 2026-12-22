package issue

import (
	"regexp"
	"slices"
)

// Права в проектах — данные доски, а не провайдера входа: роли, группы, схемы прав и участники проектов.
// Словарь прав фиксирован (код проверяет их по имени), а какая роль что может — строки scheme_grants.

const (
	PermBrowse        = "browse"
	PermCreate        = "create"
	PermEdit          = "edit"
	PermTransition    = "transition"
	PermComment       = "comment"
	PermDelete        = "delete"
	PermManageSprints = "manage_sprints"
	PermAdminister    = "administer"
)

// Permissions — словарь прав по порядку показа.
var Permissions = []string{PermBrowse, PermCreate, PermEdit, PermTransition, PermComment, PermDelete, PermManageSprints, PermAdminister}

func ValidPermission(p string) bool { return slices.Contains(Permissions, p) }

// Вид участника проекта.
const (
	SubjectUser  = "user"
	SubjectGroup = "group"
)

// Роли первого посева; дальше это обычные строки.
const (
	RoleKeyAdministrator = "administrator"
	RoleKeyDeveloper     = "developer"
	RoleKeyViewer        = "viewer"
)

// NoProject — область задач без проекта: её видит каждый действующий пользователь.
const NoProject = ""

// keyRe — ключ роли и группы.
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

// PermissionScheme — схема прав: право -> роли, у которых оно есть.
type PermissionScheme struct {
	ID      int64
	Name    string
	Default bool
	Grants  map[string][]string
}

// ProjectMember — участник проекта: пользователь (Subject — номер) или группа (Subject — ключ).
type ProjectMember struct {
	Project     string
	SubjectKind string
	Subject     string
	Role        string
}

// RightsFacts — всё, из чего складываются права одного пользователя: собирает репозиторий, решает Rights.
type RightsFacts struct {
	Admin    bool // глобальный admin или владелец
	Disabled bool
	// Members — строки участия самого пользователя и его групп.
	Members []ProjectMember
	// Projects — проект -> схема (0 — схема по умолчанию).
	Projects      map[string]int64
	DefaultScheme int64
	// Grants — схема -> роль -> права.
	Grants map[int64]map[string][]string
}

// Rights — права пользователя, посчитанные один раз; дальше только чтения.
type Rights struct {
	admin    bool
	disabled bool
	perms    map[string]map[string]bool
	projects []string
}

func ComputeRights(f RightsFacts) *Rights {
	r := &Rights{admin: f.Admin && !f.Disabled, disabled: f.Disabled, perms: map[string]map[string]bool{}}
	for p := range f.Projects {
		r.projects = append(r.projects, p)
	}
	slices.Sort(r.projects)
	if r.disabled || r.admin {
		return r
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
		}
	}
	return r
}

// Can — есть ли право в проекте. Без browse проекта для пользователя нет, остальные права там не действуют.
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

// VisibleProjects — проекты с browse и область без проекта (NoProject); отключённому — пусто.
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

// SeesAll — browse есть в каждом проекте доски.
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

// Anywhere — право perm есть хотя бы в одном проекте (заводить общий спринт).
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

// Admin — глобальный администратор: проходит любую проверку.
func (r *Rights) Admin() bool { return r != nil && r.admin }
