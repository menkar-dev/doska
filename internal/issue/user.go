package issue

import (
	"regexp"
	"strings"
	"time"
)

// Модели домена пользователей и доступа. JSON-тегов нет: форма наружу — DTO сервиса.

const (
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleEditor = "editor"
	RoleViewer = "viewer"

	// OwnerUser — учётная запись владельца: заводится при первом запуске, без пароля.
	OwnerUser = "owner"

	// bcrypt смотрит только первые 72 байта: длиннее — отказ, а не молчаливое усечение.
	MaxPassword = 72
	MinPassword = 8

	// SessionTTL — сколько живёт вход в браузере.
	SessionTTL = 30 * 24 * time.Hour
)

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// NormUsername — имя для входа в каноническом виде: без пробелов по краям и в нижнем регистре.
func NormUsername(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

// User — пользователь; хэша пароля в модели нет.
type User struct {
	ID          int64
	Username    string
	Name        string
	Role        string
	Disabled    bool
	HasPassword bool
	CreatedAt   string
}

// Member — участие пользователя в проекте.
type Member struct {
	Project  string
	UserID   int64
	Username string
	Name     string
	Role     string
}

// Credentials — пользователь и хэш пароля для проверки входа; дальше сценария хэш не уходит.
type Credentials struct {
	User *User
	Hash string
}

// Session — вход в браузере: строка sessions.
type Session struct {
	ID        string
	UserID    int64
	CreatedAt time.Time
	ExpiresAt time.Time
}

// UserInput — создание пользователя.
type UserInput struct {
	Username string
	Name     string
	Password string
	Role     string
}

// UserPatch — правка пользователя; nil-поля не трогаются.
type UserPatch struct {
	Name     *string
	Role     *string
	Disabled *bool
}
