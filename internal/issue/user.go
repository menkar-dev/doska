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

	// OwnerUser — логин владельца при первом посеве и псевдоним его подписи («owner»).
	OwnerUser = "owner"

	// Вид записи справочника: владелец (ровно один), человек (входит паролем), агент (подпись в данных, без входа).
	KindOwner = "owner"
	KindHuman = "human"
	KindAgent = "agent"

	// bcrypt смотрит только первые 72 байта: длиннее — отказ, а не молчаливое усечение.
	MaxPassword = 72
	MinPassword = 8
	// MinAdminPassword — для администраторов и владельца. Проверяется у нового пароля: прежние действуют.
	MinAdminPassword = 12

	// SessionTTL — сколько живёт вход в браузере.
	SessionTTL = 30 * 24 * time.Hour
	// SessionIdle — вход без обращений дольше этого мёртв; каждое обращение отодвигает срок, но не дальше
	// SessionTTL от входа.
	SessionIdle = 7 * 24 * time.Hour
	// sessionRefresh — срок переписывается не чаще, чем он уходит на это.
	sessionRefresh = time.Hour
)

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// NormUsername — имя для входа в каноническом виде: без пробелов по краям и в нижнем регистре.
func NormUsername(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

// User — пользователь; хэша пароля в модели нет.
type User struct {
	ID       int64
	Username string
	// Author — имя подписи в данных (assignee, author); у человека совпадает с Username, у агента — его имя.
	Author      string
	Kind        string
	Name        string
	Role        string
	Disabled    bool
	HasPassword bool
	CreatedAt   string
}

// GlobalAdmin — роль и вид дают права администратора всей доски (блокировка — отдельно). Владелец — администратор
// всегда, что бы ни стояло в роли.
func GlobalAdmin(role, kind string) bool { return role == RoleAdmin || kind == KindOwner }

// IsAdmin — действующий администратор всей доски.
func (u *User) IsAdmin() bool { return GlobalAdmin(u.Role, u.Kind) && !u.Disabled }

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
