package issue

import (
	"context"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// PasswordHasher — хэширование и проверка пароля: работа процессора, не правило (правило — какой пароль годится).
// Репозитории хэш только хранят.
type PasswordHasher interface {
	Hash(pw string) (string, error)
	// Verify — пароль подходит к хэшу.
	Verify(hash, pw string) bool
	// Burn тратит столько же времени, сколько Verify, когда проверять нечего: «нет такого» и «пароль не тот»
	// неотличимы по времени ответа.
	Burn(pw string)
}

// UserRepo — порт хранения пользователей и участников проектов: запросы и сборка модели, без правил и прав.
type UserRepo interface {
	Users(ctx context.Context) ([]*User, error)
	// UserByName — пользователь по каноническому имени; found == false — такого нет.
	UserByName(ctx context.Context, username string) (u *User, found bool, err error)
	UserByID(ctx context.Context, id int64) (u *User, found bool, err error)
	// UserByAuthor — строка справочника по имени подписи в данных.
	UserByAuthor(ctx context.Context, author string) (u *User, found bool, err error)
	// OwnerRow — единственная строка kind = owner.
	OwnerRow(ctx context.Context) (u *User, found bool, err error)
	// CredentialsOf — пользователь и хэш пароля по каноническому имени.
	CredentialsOf(ctx context.Context, username string) (c Credentials, found bool, err error)
	// Memberships — роли пользователя по проектам.
	Memberships(ctx context.Context, userID int64) (map[string]string, error)
	// Members — участники проекта; существование проекта проверяет сервис.
	Members(ctx context.Context, project string) ([]*Member, error)
	// OtherAdmins — действующие администраторы, кроме except.
	OtherAdmins(ctx context.Context, except int64) (int, error)
	// AuthorTaken — под этим именем уже пишет агент или оно уже в справочнике.
	AuthorTaken(ctx context.Context, name string) (bool, error)
	// UserByIdentity — пользователь, к которому привязана личность; found == false — привязки нет.
	UserByIdentity(ctx context.Context, provider, subject string) (u *User, found bool, err error)
	// IdentitiesOf — привязки пользователя по (provider, subject).
	IdentitiesOf(ctx context.Context, userID int64) ([]Identity, error)
	// LastSeen — последняя активность по пользователям: живой вход, запрос по личному токену или запись в задаче.
	LastSeen(ctx context.Context) (map[int64]string, error)
}

// UserTx — репозиторий над единицей работы: чтения видят её записи.
type UserTx interface {
	UserRepo
	// InsertUser заводит человека: подпись в данных — его логин.
	InsertUser(ctx context.Context, username, name, hash, role string) (int64, error)
	InsertOwnerRow(ctx context.Context, username, author, name string) (int64, error)
	// InsertAgent заводит агента по имени подписи; created == false — такое имя уже есть.
	InsertAgent(ctx context.Context, author string) (id int64, created bool, err error)
	// AddMemberEverywhere даёт пользователю роль во всех проектах, где у него её нет.
	AddMemberEverywhere(ctx context.Context, userID int64, role string) error
	SetUserName(ctx context.Context, id int64, name string) error
	SetUserRole(ctx context.Context, id int64, role string) error
	SetUserDisabled(ctx context.Context, id int64, disabled bool) error
	SetPasswordHash(ctx context.Context, id int64, hash string) error
	InsertIdentity(ctx context.Context, userID int64, provider, subject string) error
	// DeleteIdentity убирает привязку пользователя; removed == false — такой не было.
	DeleteIdentity(ctx context.Context, userID int64, provider, subject string) (removed bool, err error)
	// ReplaceMember задаёт роль в проекте; пустая снимает доступ.
	ReplaceMember(ctx context.Context, project string, user int64, role string) error
}

// SessionRepo — порт хранения входов.
type SessionRepo interface {
	// LiveSessionUser — пользователь не истёкшего входа; found == false — нет такого или истёк.
	LiveSessionUser(ctx context.Context, id string, now time.Time) (userID int64, found bool, err error)
}

// SessionTx — запись входов.
type SessionTx interface {
	SessionRepo
	InsertSession(ctx context.Context, s Session) error
	// DeleteExpired убирает входы, истёкшие к before.
	DeleteExpired(ctx context.Context, before time.Time) error
	DeleteSession(ctx context.Context, id string) error
	DeleteUserSessions(ctx context.Context, userID int64) error
}

// UserUnit — единица работы домена пользователей: репозитории над одной транзакцией и журнал настроек.
type UserUnit interface {
	UserTx() UserTx
	SessionTx() SessionTx
	TokenTx() TokenTx
	// Audit — запись журнала настроек: адресат и событие.
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

// UserUnits — граница транзакции записей домена.
type UserUnits interface {
	Write(ctx context.Context, fn func(UserUnit) error) error
}
