package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

type PermissionRepo interface {
	Roles(ctx context.Context) ([]*Role, error)
	Role(ctx context.Context, key string) (r *Role, found bool, err error)
	RoleInUse(ctx context.Context, key string) (bool, error)
	Groups(ctx context.Context) ([]*Group, error)
	Group(ctx context.Context, key string) (g *Group, found bool, err error)
	GroupInUse(ctx context.Context, key string) (bool, error)
	Schemes(ctx context.Context) ([]*PermissionScheme, error)
	Scheme(ctx context.Context, id int64) (s *PermissionScheme, found bool, err error)
	SchemeInUse(ctx context.Context, id int64) (bool, error)
	// ProjectScheme — схема проекта, 0 — схема по умолчанию; found == false — проекта нет.
	ProjectScheme(ctx context.Context, project string) (id int64, found bool, err error)
	ProjectSchemes(ctx context.Context) (map[string]int64, error)
	ProjectMembers(ctx context.Context, project string) ([]*ProjectMember, error)
	// MissingUsers — номера из ids, которых нет в справочнике.
	MissingUsers(ctx context.Context, ids []int64) ([]int64, error)
	// UserAuthors — имена подписи пользователей по номерам; неизвестных номеров в ответе нет.
	UserAuthors(ctx context.Context, ids []int64) (map[int64]string, error)
	// RightsFacts — факты прав пользователя; found == false — такого нет.
	RightsFacts(ctx context.Context, userID int64) (f RightsFacts, found bool, err error)
}

type PermissionTx interface {
	PermissionRepo
	InsertRole(ctx context.Context, r Role) error
	RenameRole(ctx context.Context, key, name string) error
	DeleteRole(ctx context.Context, key string) error
	InsertGroup(ctx context.Context, key, name string) error
	RenameGroup(ctx context.Context, key, name string) error
	SetGroupMembers(ctx context.Context, key string, users []int64) error
	DeleteGroup(ctx context.Context, key string) error
	InsertScheme(ctx context.Context, name string) (int64, error)
	RenameScheme(ctx context.Context, id int64, name string) error
	MakeDefaultScheme(ctx context.Context, id int64) error
	SetSchemeGrants(ctx context.Context, id int64, grants map[string][]string) error
	DeleteScheme(ctx context.Context, id int64) error
	// SetProjectScheme — 0 возвращает проект к схеме по умолчанию.
	SetProjectScheme(ctx context.Context, project string, id int64) error
	// SetProjectMember задаёт роль участника; пустая роль снимает участие.
	SetProjectMember(ctx context.Context, m ProjectMember) error
}

// PermissionUnit — единица работы домена прав и журнал настроек.
type PermissionUnit interface {
	PermissionTx() PermissionTx
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

type PermissionUnits interface {
	Write(ctx context.Context, fn func(PermissionUnit) error) error
}
