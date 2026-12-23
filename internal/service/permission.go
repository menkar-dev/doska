package service

import (
	"context"
	"log"
	"slices"
	"strconv"
	"sync"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// PermissionService — роли, группы, схемы прав, участники проектов и решатель прав Can/VisibleProjects.
// Правила записи — internal/issue/permission_write.go; правка — глобальному администратору, участники
// проекта — ещё и тому, у кого в проекте administer.
type PermissionService struct {
	repo  issue.PermissionRepo
	units issue.PermissionUnits
	users issue.UserRepo
	acl   Access
}

// Права, по которым интерфейс показывает действия.
const (
	PermBrowse        = issue.PermBrowse
	PermCreate        = issue.PermCreate
	PermEdit          = issue.PermEdit
	PermTransition    = issue.PermTransition
	PermComment       = issue.PermComment
	PermDelete        = issue.PermDelete
	PermManageSprints = issue.PermManageSprints
	PermAdminister    = issue.PermAdminister
)

// Permissions — словарь прав по порядку показа.
func Permissions() []string { return slices.Clone(issue.Permissions) }

// BuiltinRole — роль посева: её можно переименовать, но не удалить.
func BuiltinRole(key string) bool { return slices.Contains(issue.BuiltinRoles, key) }

func NewPermissionService(repo issue.PermissionRepo, units issue.PermissionUnits, users issue.UserRepo, acl Access) *PermissionService {
	return &PermissionService{repo: repo, units: units, users: users, acl: acl}
}

func (s *Service) Permissions() *PermissionService { return s.permissions }

func (s *PermissionService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

// rightsCache — права, посчитанные за один запрос: пользователь -> права.
type rightsCache struct {
	mu sync.Mutex
	m  map[int64]*issue.Rights
}

type rightsCacheKey struct{}

// WithRightsCache — права в этом контексте считаются один раз на пользователя; ставит адаптер на входе запроса.
func WithRightsCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, rightsCacheKey{}, &rightsCache{m: map[int64]*issue.Rights{}})
}

// Rights — права пользователя; неизвестный пользователь — без прав.
func (s *PermissionService) Rights(ctx context.Context, userID int64) (*issue.Rights, error) {
	c, _ := ctx.Value(rightsCacheKey{}).(*rightsCache)
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if r, ok := c.m[userID]; ok {
			return r, nil
		}
	}
	f, found, err := s.repo.RightsFacts(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !found {
		f = issue.RightsFacts{Disabled: true}
	}
	r := issue.ComputeRights(f)
	if c != nil {
		c.m[userID] = r
	}
	return r, nil
}

// Can — есть ли у пользователя право в проекте (NoProject — задачи без проекта). Сбой чтения — отказ.
func (s *PermissionService) Can(ctx context.Context, userID int64, perm, project string) bool {
	r, err := s.Rights(ctx, userID)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("права пользователя #%d: %v", userID, err)
		}
		return false
	}
	return r.Can(perm, project)
}

// VisibleProjects — проекты, которые пользователь видит, и NoProject; сбой чтения — пусто.
func (s *PermissionService) VisibleProjects(ctx context.Context, userID int64) map[string]bool {
	r, err := s.Rights(ctx, userID)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("права пользователя #%d: %v", userID, err)
		}
		return map[string]bool{}
	}
	return r.VisibleProjects()
}

// requireProjectAdmin — участниками проекта распоряжается глобальный администратор или тот, у кого там administer.
func (s *PermissionService) requireProjectAdmin(ctx context.Context, project string) error {
	if s.acl.IsAdmin(ctx) {
		return nil
	}
	if p := PrincipalOf(ctx); p != nil && s.Can(ctx, p.UserID, issue.PermAdminister, project) {
		return nil
	}
	return issue.RequireAdmin(false)
}

func (s *PermissionService) Roles(ctx context.Context) ([]*RoleDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	rs, err := s.repo.Roles(ctx)
	return roleDTOs(rs), err
}

func (s *PermissionService) CreateRole(ctx context.Context, in RoleInputDTO) (*RoleDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	r, err := issue.CreateRole(ctx, s.units, in.Key, in.Name)
	return roleDTO(r), err
}

func (s *PermissionService) RenameRole(ctx context.Context, key, name string) (*RoleDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	r, err := issue.RenameRole(ctx, s.units, key, name)
	return roleDTO(r), err
}

func (s *PermissionService) DeleteRole(ctx context.Context, key string) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.DeleteRole(ctx, s.units, key)
}

func (s *PermissionService) Groups(ctx context.Context) ([]*GroupDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	gs, err := s.repo.Groups(ctx)
	return groupDTOs(gs), err
}

func (s *PermissionService) CreateGroup(ctx context.Context, in GroupInputDTO) (*GroupDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	g, err := issue.CreateGroup(ctx, s.units, in.Key, in.Name, in.Members)
	return groupDTO(g), err
}

func (s *PermissionService) UpdateGroup(ctx context.Context, key string, in GroupPatchDTO) (*GroupDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	g, err := issue.UpdateGroup(ctx, s.units, key, in.model())
	return groupDTO(g), err
}

func (s *PermissionService) DeleteGroup(ctx context.Context, key string) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.DeleteGroup(ctx, s.units, key)
}

func (s *PermissionService) Schemes(ctx context.Context) ([]*SchemeDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	xs, err := s.repo.Schemes(ctx)
	return schemeDTOs(xs), err
}

// SchemeOfProjects — действующая схема каждого проекта: своя или схема по умолчанию.
func (s *PermissionService) SchemeOfProjects(ctx context.Context) (map[string]int64, error) {
	schemes, err := s.Schemes(ctx)
	if err != nil {
		return nil, err
	}
	out, err := s.repo.ProjectSchemes(ctx)
	if err != nil {
		return nil, err
	}
	for _, x := range schemes {
		for project, id := range out {
			if x.Default && id == 0 {
				out[project] = x.ID
			}
		}
	}
	return out, nil
}

func (s *PermissionService) CreateScheme(ctx context.Context, in SchemeInputDTO) (*SchemeDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	x, err := issue.CreateScheme(ctx, s.units, in.Name, in.Grants)
	return schemeDTO(x), err
}

func (s *PermissionService) UpdateScheme(ctx context.Context, id int64, in SchemePatchDTO) (*SchemeDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	x, err := issue.UpdateScheme(ctx, s.units, id, in.model())
	return schemeDTO(x), err
}

func (s *PermissionService) DeleteScheme(ctx context.Context, id int64) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.DeleteScheme(ctx, s.units, id)
}

// SetProjectScheme — схема проекта; 0 — схема по умолчанию. Только глобальному администратору: схема
// решает права всех участников.
func (s *PermissionService) SetProjectScheme(ctx context.Context, project string, in ProjectSchemeInputDTO) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.SetProjectScheme(ctx, s.units, project, in.Scheme, in.IfSeen.model())
}

// ProjectAccess — схема и участники проекта.
func (s *PermissionService) ProjectAccess(ctx context.Context, project string) (*ProjectAccessDTO, error) {
	if err := s.requireProjectAdmin(ctx, project); err != nil {
		return nil, err
	}
	id, found, err := s.repo.ProjectScheme(ctx, project)
	if err == nil && !found {
		return nil, issue.RequireWrite(false, false, project)
	}
	if err != nil {
		return nil, err
	}
	ms, err := s.repo.ProjectMembers(ctx, project)
	if err != nil {
		return nil, err
	}
	return &ProjectAccessDTO{Project: project, Scheme: id, Members: projectMemberDTOs(ms)}, nil
}

// ProjectPeople — всё для страницы участников: они сами, роли и кандидаты по именам, схема и кто видит проект.
// Администратору проекта из справочника достаются только имена и вид записи.
func (s *PermissionService) ProjectPeople(ctx context.Context, project string) (*ProjectPeopleDTO, error) {
	acc, err := s.ProjectAccess(ctx, project)
	if err != nil {
		return nil, err
	}
	roles, err := s.repo.Roles(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := s.repo.Groups(ctx)
	if err != nil {
		return nil, err
	}
	schemes, err := s.repo.Schemes(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.users.Users(ctx)
	if err != nil {
		return nil, err
	}
	out := &ProjectPeopleDTO{Scheme: acc.Scheme, Roles: roleDTOs(roles)}
	var grants map[string][]string
	for _, x := range schemes {
		if x.ID == acc.Scheme || (acc.Scheme == 0 && x.Default) {
			out.SchemeName, grants = x.Name, x.Grants
		}
		out.Schemes = append(out.Schemes, SchemeRefDTO{ID: x.ID, Name: x.Name, Default: x.Default})
	}
	member := map[string]string{}
	var ms []*issue.ProjectMember
	for _, m := range acc.Members {
		member[m.SubjectKind+":"+m.Subject] = m.Role
		ms = append(ms, &issue.ProjectMember{Project: project, SubjectKind: m.SubjectKind, Subject: m.Subject, Role: m.Role})
	}
	put := func(p PersonDTO, disabled bool) {
		if role, ok := member[p.SubjectKind+":"+p.Subject]; ok {
			p.Role = role
			out.Members = append(out.Members, p)
		} else if !disabled {
			out.Candidates = append(out.Candidates, p)
		}
	}
	for _, g := range groups {
		put(PersonDTO{SubjectKind: issue.SubjectGroup, Subject: g.Key, Label: g.Name, Kind: issue.SubjectGroup, Size: len(g.Members)}, false)
	}
	for _, u := range users {
		d := userDTO(u)
		put(PersonDTO{SubjectKind: issue.SubjectUser, Subject: strconv.FormatInt(u.ID, 10), Label: d.Login(), Name: d.Name, Kind: u.Kind, Disabled: u.Disabled}, u.Disabled)
	}
	names := map[string]string{}
	for _, r := range roles {
		names[r.Key] = r.Name
	}
	for _, v := range issue.ProjectViewers(users, ms, groups, grants) {
		x := ViewerDTO{Label: userDTO(v.User).Login(), Admin: v.Admin}
		for _, k := range v.Roles {
			x.Roles = append(x.Roles, names[k])
		}
		out.Viewers = append(out.Viewers, x)
	}
	return out, nil
}

func (s *PermissionService) SetProjectMember(ctx context.Context, project string, in ProjectMemberInputDTO) error {
	if err := s.requireProjectAdmin(ctx, project); err != nil {
		return err
	}
	return issue.SetProjectMember(ctx, s.units, issue.ProjectMember{Project: project, SubjectKind: in.SubjectKind, Subject: in.Subject, Role: in.Role}, in.IfSeen.model())
}
