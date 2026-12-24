package service

import (
	"context"
	"github.com/menkar-dev/doska/internal/i18n"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// UserService — пользователи, участники проектов и пароли; AuthService — вход, входы по cookie и принципал.
// Права администратора проверяет сервис, правила — internal/issue (user_*.go), хэш пароля считает порт.

const OwnerUser = issue.OwnerUser

const (
	SessionTTL       = issue.SessionTTL
	SessionIdle      = issue.SessionIdle
	MinPassword      = issue.MinPassword
	MinAdminPassword = issue.MinAdminPassword
)

const (
	RoleEditor = issue.RoleEditor
	RoleAdmin  = issue.RoleAdmin
	RoleMember = issue.RoleMember
)

// Вид записи справочника.
const (
	KindOwner = issue.KindOwner
	KindHuman = issue.KindHuman
	KindAgent = issue.KindAgent
)

// Principal — кто выполняет запрос (модель прав); кладёт в контекст адаптер аутентификации.
type Principal = issue.Principal

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return issue.WithPrincipal(ctx, p)
}

func PrincipalOf(ctx context.Context) *Principal { return issue.PrincipalOf(ctx) }

// WithWriter — агент по личному токену: чтения и записи по его правам.
func WithWriter(ctx context.Context, p *Principal) context.Context { return issue.WithWriter(ctx, p) }

func NormUsername(v string) string { return issue.NormUsername(v) }

// IsAdmin — читающий администратор: настройки, пользователи, спринты, релизы.
func IsAdmin(ctx context.Context) bool { return principalAccess{}.IsAdmin(ctx) }

// RequireAdmin — отказ 403, если читающий не администратор.
func RequireAdmin(ctx context.Context) error { return issue.RequireAdmin(IsAdmin(ctx)) }

type UserService struct {
	repo     issue.UserRepo
	units    issue.UserUnits
	hasher   issue.PasswordHasher
	projects issue.ProjectRepo
	acl      Access
}

func NewUserService(repo issue.UserRepo, units issue.UserUnits, hasher issue.PasswordHasher, projects issue.ProjectRepo, acl Access) *UserService {
	return &UserService{repo: repo, units: units, hasher: hasher, projects: projects, acl: acl}
}

func (s *Service) Users() *UserService { return s.users }

func (s *UserService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

// checkProject — проект есть и виден читающему; иначе NotFound.
func (s *UserService) checkProject(ctx context.Context, key string) error {
	return issue.RequireProject(ctx, s.projects, key, func(k string) bool { return s.acl.CanSee(ctx, k) })
}

// List — все пользователи; видит только администратор.
func (s *UserService) List(ctx context.Context) ([]*UserDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	us, err := s.repo.Users(ctx)
	return userDTOs(us), err
}

// LastSeen — последняя активность пользователей; видит только администратор.
func (s *UserService) LastSeen(ctx context.Context) (map[int64]string, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.repo.LastSeen(ctx)
}

// Members — участники проекта; видит только администратор.
func (s *UserService) Members(ctx context.Context, project string) ([]*MemberDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	ms, err := issue.ProjectMembers(ctx, s.repo, s.checkProject, project)
	return memberDTOs(ms), err
}

// ByID — пользователь по номеру; нет такого — NotFound.
func (s *UserService) ByID(ctx context.Context, id int64) (*UserDTO, error) {
	u, err := issue.LoadUser(ctx, s.repo, id)
	return userDTO(u), err
}

// Exists — имя занято учётной записью (owner — тоже она).
func (s *UserService) Exists(ctx context.Context, name string) bool {
	_, err := issue.LoadUserByName(ctx, s.repo, name)
	return err == nil
}

// OwnerWithoutPassword — у владельца ещё нет пароля: в браузер его пускает токен сервиса.
func (s *UserService) OwnerWithoutPassword(ctx context.Context) bool {
	o, err := issue.LoadOwner(ctx, s.repo)
	return err == nil && !o.HasPassword
}

func (s *UserService) Create(ctx context.Context, in UserInputDTO) (*UserDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := issue.CreateUser(ctx, s.units, s.hasher, in.model())
	if err != nil {
		return nil, err
	}
	return s.ByID(ctx, id)
}

// CreateAgent — сервисная учётка агента: без пароля, глобальной роли и проектов; role — роль в пуле или пусто.
func (s *UserService) CreateAgent(ctx context.Context, name, role string) (*UserDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := issue.CreateAgent(ctx, s.units, name, role)
	if err != nil {
		return nil, err
	}
	return s.ByID(ctx, id)
}

func (s *UserService) Update(ctx context.Context, id int64, p UserPatchDTO) (*UserDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := issue.UpdateUser(ctx, s.units, id, p.model()); err != nil {
		return nil, err
	}
	return s.ByID(ctx, id)
}

// IdentityDTO — привязка личности наружу.
type IdentityDTO struct {
	Provider  string `json:"provider"`
	Subject   string `json:"subject"`
	CreatedAt string `json:"created_at"`
}

// Identities — привязки пользователя.
func (s *UserService) Identities(ctx context.Context, id int64) ([]IdentityDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	is, err := issue.Identities(ctx, s.repo, id)
	if err != nil {
		return nil, err
	}
	out := make([]IdentityDTO, len(is))
	for i, x := range is {
		out[i] = IdentityDTO{x.Provider, x.Subject, x.CreatedAt}
	}
	return out, nil
}

// BindIdentity — явная привязка личности внешнего провайдера.
func (s *UserService) BindIdentity(ctx context.Context, id int64, provider, subject string) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.BindIdentity(ctx, s.units, id, provider, subject)
}

func (s *UserService) UnbindIdentity(ctx context.Context, id int64, provider, subject string) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.UnbindIdentity(ctx, s.units, id, provider, subject)
}

// SetPassword — права не проверяет: право на входе адаптера (см. issue.SetPassword).
func (s *UserService) SetPassword(ctx context.Context, username, pw string, revokeTokens bool) error {
	return issue.SetPassword(ctx, s.units, s.hasher, username, pw, revokeTokens)
}

// SetPasswordOnServer — пароль командой на машине доски, в том числе первый пароль владельца.
func (s *UserService) SetPasswordOnServer(ctx context.Context, username, pw string, revokeTokens bool) error {
	return issue.SetPasswordOnServer(ctx, s.units, s.hasher, username, pw, revokeTokens)
}

// SeedOwnerPassword задаёт пароль owner из окружения один раз: если пароль уже есть, не трогает.
func (s *UserService) SeedOwnerPassword(ctx context.Context, pw string) (bool, error) {
	return issue.SeedOwnerPassword(ctx, s.units, s.repo, s.hasher, pw)
}

// SetMember задаёт роль пользователя в проекте; пустая снимает доступ.
func (s *UserService) SetMember(ctx context.Context, project string, userID int64, role string) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.SetMember(ctx, s.units, s.repo, s.checkProject, project, userID, role)
}

// AuthService — вход по паролю, входы по cookie и принципал запроса.
type AuthService struct {
	users    issue.UserRepo
	sessions issue.SessionRepo
	units    issue.UserUnits
	hasher   issue.PasswordHasher
	perms    issue.PermissionRepo
}

func NewAuthService(users issue.UserRepo, sessions issue.SessionRepo, units issue.UserUnits, hasher issue.PasswordHasher, perms issue.PermissionRepo) *AuthService {
	return &AuthService{users: users, sessions: sessions, units: units, hasher: hasher, perms: perms}
}

func (s *Service) Auth() *AuthService { return s.auth }

// Authenticate проверяет пароль: отключённый и несуществующий пользователь, пустой хэш и неверный пароль
// неотличимы для вызывающего (и по времени ответа).
func (s *AuthService) Authenticate(ctx context.Context, username, pw string) (*UserDTO, error) {
	u, err := issue.Authenticate(ctx, s.users, s.hasher, username, pw)
	return userDTO(u), err
}

// ErrBadLogin — вход не удался.
var ErrBadLogin = issue.ErrBadLogin

// LegacyOwner — вход общим токеном: пока у owner нет пароля (до DOSKA_ADMIN_PASSWORD или -set-password), его
// пускает токен сервиса; tokenOK сверяет введённое с токеном. nil — вход не удался.
func (s *AuthService) LegacyOwner(ctx context.Context, secret string, tokenOK func(string) bool) *UserDTO {
	if o, err := issue.LoadOwner(ctx, s.users); err == nil && !o.HasPassword && !o.Disabled && tokenOK(secret) {
		return userDTO(o)
	}
	return nil
}

// Провайдеры входа, с которыми заведена учётка владельца: только они вправе назвать его.
const (
	ProviderBuiltin = issue.ProviderBuiltin
	ProviderLegacy  = issue.ProviderLegacy
)

// UserForIdentity — учётная запись по личности, которую назвал провайдер входа (issue.LoginUser).
func (s *AuthService) UserForIdentity(ctx context.Context, provider, subject string) (*UserDTO, bool) {
	u, found, err := issue.LoginUser(ctx, s.users, provider, subject)
	if err != nil || !found {
		return nil, false
	}
	return userDTO(u), true
}

// PrincipalFor собирает принципала пользователя входа: администратор или права по проектам.
func (s *AuthService) PrincipalFor(ctx context.Context, u *UserDTO) (*Principal, error) {
	return issue.PrincipalFor(ctx, s.perms, &issue.User{ID: u.ID, Username: u.Username, Kind: u.Kind, Role: u.Role, Disabled: u.Disabled})
}

// WriterByID — принципал агента по номеру пользователя (MCP: личность доходит до инструментов заголовком).
func (s *AuthService) WriterByID(ctx context.Context, id int64) (*Principal, error) {
	u, found, err := s.users.UserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found || u.Disabled {
		return nil, i18n.NotFound("err.nf.user", id)
	}
	return issue.PrincipalFor(ctx, s.perms, u)
}

// OpenSession заводит вход и возвращает его номер; заодно убирает истёкшие.
func (s *AuthService) OpenSession(ctx context.Context, userID int64, byToken bool, issued, expires time.Time) (string, error) {
	return issue.OpenSession(ctx, s.units, userID, byToken, issued, expires)
}

// SessionUser — пользователь живого входа; вход отключённого пользователя мёртв.
func (s *AuthService) SessionUser(ctx context.Context, id string, now time.Time) (*UserDTO, bool) {
	u, ok := issue.SessionUser(ctx, s.sessions, s.users, s.units, id, now)
	return userDTO(u), ok
}

// CloseSession отзывает вход: унесённая cookie после этого мертва.
func (s *AuthService) CloseSession(ctx context.Context, id string) error {
	return issue.CloseSession(ctx, s.units, id)
}
