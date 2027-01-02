package issue

import (
	"context"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Repositories only store the hash.
type PasswordHasher interface {
	Hash(pw string) (string, error)
	Verify(hash, pw string) bool
	// "No such user" and "wrong password" take the same time.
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
	// Other than except.
	OtherAdmins(ctx context.Context, except int64) (int, error)
	// An agent writes under it, or it is already in the directory.
	AuthorTaken(ctx context.Context, name string) (bool, error)
	// found is false if there is no binding.
	UserByIdentity(ctx context.Context, provider, subject string) (u *User, found bool, err error)
	IdentitiesOf(ctx context.Context, userID int64) ([]Identity, error)
	// A sign-in, a request with a personal token or an entry in an issue.
	LastSeen(ctx context.Context) (map[int64]string, error)
}

type UserTx interface {
	UserRepo
	// the signature in the data is the login
	InsertUser(ctx context.Context, username, name, hash, role string) (int64, error)
	InsertOwnerRow(ctx context.Context, username, author, name string) (int64, error)
	// created is false if the name exists.
	InsertAgent(ctx context.Context, author string) (id int64, created bool, err error)
	SetUserName(ctx context.Context, id int64, name string) error
	SetUserLang(ctx context.Context, id int64, lang string) error
	SetUserRole(ctx context.Context, id int64, role string) error
	SetUserDisabled(ctx context.Context, id int64, disabled bool) error
	SetPasswordHash(ctx context.Context, id int64, hash string) error
	InsertIdentity(ctx context.Context, userID int64, provider, subject string) error
	DeleteIdentity(ctx context.Context, userID int64, provider, subject string) (removed bool, err error)
	// An empty role removes access.
	ReplaceMember(ctx context.Context, project string, user int64, role string) error
	// The role held in person and its name in the legacy editor/viewer list; empty if none.
	DirectMember(ctx context.Context, project string, user int64) (role, legacy string, err error)
}

type SessionRepo interface {
	// found is false if there is none or it expired.
	LiveSession(ctx context.Context, id string, now time.Time) (s Session, found bool, err error)
}

type SessionTx interface {
	SessionRepo
	InsertSession(ctx context.Context, s Session) error
	DeleteExpired(ctx context.Context, before time.Time) error
	DeleteSession(ctx context.Context, id string) error
	SetSessionExpiry(ctx context.Context, id string, expires time.Time) error
	DeleteUserSessions(ctx context.Context, userID int64) error
	// empty keep deletes all
	DeleteOtherUserSessions(ctx context.Context, userID int64, keep string) error
	// returns how many wrong codes the pending sign-in has had
	CountWrongOnPending(ctx context.Context, id string) (int, error)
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
