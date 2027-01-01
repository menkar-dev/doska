package issue

import (
	"regexp"
	"strings"
	"time"
)

// Без JSON-тегов: форма наружу — DTO сервиса.

const (
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleEditor = "editor"
	RoleViewer = "viewer"

	// и псевдоним его подписи
	OwnerUser = "owner"

	// owner ровно один; агент — подпись в данных, без входа
	KindOwner = "owner"
	KindHuman = "human"
	KindAgent = "agent"

	// bcrypt смотрит только первые 72 байта: длиннее — отказ, а не молчаливое усечение.
	MaxPassword = 72
	MinPassword = 8
	// Проверяется только у нового пароля.
	MinAdminPassword = 12

	SessionTTL = 30 * 24 * time.Hour
	// Каждое обращение отодвигает срок, но не дальше SessionTTL от входа.
	SessionIdle    = 7 * 24 * time.Hour
	sessionRefresh = time.Hour
)

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

func NormUsername(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

type User struct {
	ID       int64
	Username string
	// у человека — Username, у агента — имя
	Author      string
	Kind        string
	Name        string
	Role        string
	Disabled    bool
	HasPassword bool
	CreatedAt   string
	Lang        string // of the interface; empty: as the browser says
}

// owner — администратор всегда; блокировка — отдельно.
func GlobalAdmin(role, kind string) bool { return role == RoleAdmin || kind == KindOwner }

func (u *User) IsAdmin() bool { return GlobalAdmin(u.Role, u.Kind) && !u.Disabled }

type Member struct {
	Project  string
	UserID   int64
	Username string
	Name     string
	Role     string
}

// дальше сценария хэш не уходит
type Credentials struct {
	User *User
	Hash string
}

type Session struct {
	ID        string
	UserID    int64
	CreatedAt time.Time
	ExpiresAt time.Time
}

type UserInput struct {
	Username string
	Name     string
	Password string
	Role     string
}

type UserPatch struct {
	Name     *string
	Role     *string
	Disabled *bool
}
