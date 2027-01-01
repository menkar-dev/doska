package issue

import (
	"context"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Репозитории хэш только хранят.
type PasswordHasher interface {
	Hash(pw string) (string, error)
	Verify(hash, pw string) bool
	// «Нет такого» и «пароль не тот» неотличимы по времени ответа.
	Burn(pw string)
}

type UserRepo interface {
	Users(ctx context.Context) ([]*User, error)
	UserByName(ctx context.Context, username string) (u *User, found bool, err error)
	UserByID(ctx context.Context, id int64) (u *User, found bool, err error)
	UserByAuthor(ctx context.Context, author string) (u *User, found bool, err error)
	OwnerRow(ctx context.Context) (u *User, found bool, err error)
	CredentialsOf(ctx context.Context, username string) (c Credentials, found bool, err error)
	Memberships(ctx context.Context, userID int64) (map[string]string, error)
	Members(ctx context.Context, project string) ([]*Member, error)
	// Кроме except.
	OtherAdmins(ctx context.Context, except int64) (int, error)
	// Пишет агент или уже есть в справочнике.
	AuthorTaken(ctx context.Context, name string) (bool, error)
	// found == false — привязки нет.
	UserByIdentity(ctx context.Context, provider, subject string) (u *User, found bool, err error)
	IdentitiesOf(ctx context.Context, userID int64) ([]Identity, error)
	// Вход, запрос по личному токену или запись в задаче.
	LastSeen(ctx context.Context) (map[int64]string, error)
}

type UserTx interface {
	UserRepo
	// подпись в данных — его логин
	InsertUser(ctx context.Context, username, name, hash, role string) (int64, error)
	InsertOwnerRow(ctx context.Context, username, author, name string) (int64, error)
	// created == false — такое имя уже есть.
	InsertAgent(ctx context.Context, author string) (id int64, created bool, err error)
	SetUserName(ctx context.Context, id int64, name string) error
	SetUserLang(ctx context.Context, id int64, lang string) error
	SetUserRole(ctx context.Context, id int64, role string) error
	SetUserDisabled(ctx context.Context, id int64, disabled bool) error
	SetPasswordHash(ctx context.Context, id int64, hash string) error
	InsertIdentity(ctx context.Context, userID int64, provider, subject string) error
	DeleteIdentity(ctx context.Context, userID int64, provider, subject string) (removed bool, err error)
	// Пустая роль снимает доступ.
	ReplaceMember(ctx context.Context, project string, user int64, role string) error
	// DirectMember is the role the user holds in person and how the legacy editor/viewer list names it; empty — none.
	DirectMember(ctx context.Context, project string, user int64) (role, legacy string, err error)
}

type SessionRepo interface {
	// found == false — нет такого или истёк.
	LiveSession(ctx context.Context, id string, now time.Time) (s Session, found bool, err error)
}

type SessionTx interface {
	SessionRepo
	InsertSession(ctx context.Context, s Session) error
	DeleteExpired(ctx context.Context, before time.Time) error
	DeleteSession(ctx context.Context, id string) error
	SetSessionExpiry(ctx context.Context, id string, expires time.Time) error
	DeleteUserSessions(ctx context.Context, userID int64) error
	// keep empty: all of them
	DeleteOtherUserSessions(ctx context.Context, userID int64, keep string) error
	// one more wrong code for a pending sign-in; returns how many it had
	CountWrongOnPending(ctx context.Context, id string) (int, error)
	// false: there was no such row
	TakeSession(ctx context.Context, id string) (bool, error)
}

type UserUnit interface {
	UserTx() UserTx
	SessionTx() SessionTx
	TokenTx() TokenTx
	AgentTx() AgentTx
	RunTx() RunTx
	SecondStepTx() SecondStepTx
	TaskScope() Tx
	Rights() PermissionRepo
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

type UserUnits interface {
	Write(ctx context.Context, fn func(UserUnit) error) error
}
