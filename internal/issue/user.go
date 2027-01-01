package issue

import (
	"regexp"
	"strings"
	"time"
)

// No JSON tags: the service DTO is the outward form.

const (
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleEditor = "editor"
	RoleViewer = "viewer"

	// also the alias of its signature
	OwnerUser = "owner"

	// there is exactly one owner; an agent is a signature in the data without sign-in
	KindOwner = "owner"
	KindHuman = "human"
	KindAgent = "agent"

	// bcrypt reads the first 72 bytes only, so longer is refused rather than truncated.
	MaxPassword = 72
	MinPassword = 8
	// Checked for a new password only.
	MinAdminPassword = 12

	SessionTTL = 30 * 24 * time.Hour
	// Each use pushes the expiry, but never past SessionTTL after sign-in.
	SessionIdle    = 7 * 24 * time.Hour
	sessionRefresh = time.Hour
)

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

func NormUsername(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

type User struct {
	ID       int64
	Username string
	// Username for a person, the name for an agent
	Author      string
	Kind        string
	Name        string
	Role        string
	Disabled    bool
	HasPassword bool
	CreatedAt   string
	Lang        string // UI language; empty follows the browser
}

// owner is always an administrator; blocking is separate.
func GlobalAdmin(role, kind string) bool { return role == RoleAdmin || kind == KindOwner }

func (u *User) IsAdmin() bool { return GlobalAdmin(u.Role, u.Kind) && !u.Disabled }

type Member struct {
	Project  string
	UserID   int64
	Username string
	Name     string
	Role     string
}

// the hash goes no further than the use case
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
