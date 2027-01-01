package issue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Права проверяет сервис до вызова.

func CreateUser(ctx context.Context, units UserUnits, h PasswordHasher, in UserInput) (int64, error) {
	name := NormUsername(in.Username)
	if !usernameRE.MatchString(name) {
		return 0, i18n.Invalid("err.users.username")
	}
	role := in.Role
	if role == "" {
		role = RoleMember
	}
	if role != RoleAdmin && role != RoleMember {
		return 0, i18n.Invalid("err.users.role")
	}
	display, err := displayName(in.Name)
	if err != nil {
		return 0, err
	}
	if err := CheckPassword(in.Password, role == RoleAdmin); err != nil {
		return 0, err
	}
	hash, err := h.Hash(in.Password)
	if err != nil {
		return 0, err
	}
	var id int64
	err = units.Write(ctx, func(u UserUnit) error {
		users := u.UserTx()
		_, taken, err := users.UserByName(ctx, name)
		if err != nil {
			return err
		}
		if taken {
			return i18n.Conflict("err.conflict.user_exists", name)
		}
		// Занятое имя заперлось бы для токена и отдало бы пользователю чужие записи.
		if taken, err = users.AuthorTaken(ctx, name); err != nil {
			return err
		}
		if taken {
			return i18n.Conflict("err.conflict.name_is_author", name)
		}
		if id, err = users.InsertUser(ctx, name, display, hash, role); err != nil {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "user:"+name, Ev("au.user_created", name, role))
	})
	return id, err
}

func byOwner(ctx context.Context) bool {
	p := PrincipalOf(ctx)
	return p != nil && p.Owner
}

// SetLang is a person's own choice, so nothing is written to the journal of settings.
func SetLang(ctx context.Context, units UserUnits, userID int64, lang string) error {
	if !i18n.ValidLang(lang) {
		return i18n.Invalid("err.users.lang", strings.Join(i18n.Langs, ", "))
	}
	return units.Write(ctx, func(u UserUnit) error { return u.UserTx().SetUserLang(ctx, userID, lang) })
}

// Право администратора проверяет вызывающий: этим пользуются и свой пароль, и -set-password без принципала. Пароль owner меняется только из самой учётной записи, у агента пароля нет.
func SetPassword(ctx context.Context, units UserUnits, h PasswordHasher, username, pw string, revokeTokens bool) error {
	return setPassword(ctx, units, h, username, pw, revokeTokens, false)
}

func SetPasswordOnServer(ctx context.Context, units UserUnits, h PasswordHasher, username, pw string, revokeTokens bool) error {
	return setPassword(ctx, units, h, username, pw, revokeTokens, true)
}

func setPassword(ctx context.Context, units UserUnits, h PasswordHasher, username, pw string, revokeTokens, onServer bool) error {
	if err := CheckPassword(pw, false); err != nil {
		return err
	}
	hash, err := h.Hash(pw)
	if err != nil {
		return err
	}
	name := NormUsername(username)
	return units.Write(ctx, func(u UserUnit) error {
		user, found, err := u.UserTx().UserByName(ctx, name)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.user", username)
		}
		if user.Kind == KindAgent {
			return i18n.Invalid("err.users.agent_password")
		}
		if user.Kind == KindOwner && !user.HasPassword && !onServer {
			return i18n.Forbidden("err.users.owner_first_password")
		}
		if user.Kind == KindOwner && !onServer && !byOwner(ctx) {
			return i18n.Forbidden("err.users.owner_password")
		}
		if err := CheckPassword(pw, GlobalAdmin(user.Role, user.Kind)); err != nil {
			return err
		}
		if err := u.UserTx().SetPasswordHash(ctx, user.ID, hash); err != nil {
			return err
		}
		if err := u.SessionTx().DeleteUserSessions(ctx, user.ID); err != nil {
			return err
		}
		if err := dropLauncher(ctx, u, user); err != nil {
			return err
		}
		if revokeTokens {
			n, err := u.TokenTx().RevokeUserTokens(ctx, user.ID, time.Now().UTC().Format(TimeLayout))
			if err != nil {
				return err
			}
			if n > 0 {
				if err := u.Audit(ctx, AuditWho(ctx), "user:"+name, Ev("au.user_tokens_revoked", name, n)); err != nil {
					return err
				}
			}
		}
		return u.Audit(ctx, AuditWho(ctx), "user:"+name, Ev("au.user_password", name))
	})
}

// Только если пароля ещё нет.
func SeedOwnerPassword(ctx context.Context, units UserUnits, r UserRepo, h PasswordHasher, pw string) (bool, error) {
	o, err := LoadOwner(ctx, r)
	if err != nil || o.HasPassword || pw == "" {
		return false, err
	}
	return true, SetPasswordOnServer(ctx, units, h, o.Username, pw, true)
}

// Без пароля войти можно только токеном сервиса; DOSKA_ADMIN_PASSWORD задаёт его сразу.
func EnsureOwner(ctx context.Context, units UserUnits, r UserRepo) error {
	err := units.Write(ctx, func(u UserUnit) error {
		_, found, err := u.UserTx().OwnerRow(ctx)
		if err != nil || found {
			return err
		}
		_, err = u.UserTx().InsertOwnerRow(ctx, OwnerUser, DefaultOwnerAuthor, "Owner")
		return err
	})
	if err != nil {
		return err
	}
	o, err := LoadOwner(ctx, r)
	if err != nil {
		return err
	}
	SetOwner(o.Author)
	return nil
}

const maxDisplayName = 80

func displayName(v string) (string, error) {
	v = strings.TrimSpace(v)
	// bidi overrides would reorder the text around the name
	bad := strings.ContainsFunc(v, func(r rune) bool {
		return unicode.IsControl(r) || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
	})
	if bad || utf8.RuneCountInString(v) > maxDisplayName {
		return "", i18n.Invalid("err.users.display_name")
	}
	return v, nil
}

// как у прочих коротких полей
const maxAuthor = 200

// В уже заведённых проектах роль выдают отдельно; в новых агент сразу Developer (CreateProject).
// author is the signature; an empty display name shows it.
func CreateAgent(ctx context.Context, units UserUnits, author, display, role string) (int64, error) {
	author, role = strings.TrimSpace(author), strings.ToLower(strings.TrimSpace(role))
	if role != "" && !agentRoleRE.MatchString(role) {
		return 0, i18n.Invalid("err.agents.role")
	}
	if author == "" || len(author) > maxAuthor {
		return 0, i18n.Invalid("err.users.agent_name")
	}
	display, err := displayName(display)
	if err != nil {
		return 0, err
	}
	var id int64
	err = units.Write(ctx, func(u UserUnit) error {
		users := u.UserTx()
		_, taken, err := users.UserByName(ctx, NormUsername(author))
		if err != nil {
			return err
		}
		created := false
		if !taken && !ReservedSignature(author) {
			if id, created, err = users.InsertAgent(ctx, author); err != nil {
				return err
			}
		}
		if !created {
			return i18n.Conflict("err.conflict.user_exists", author)
		}
		if display != "" {
			if err := users.SetUserName(ctx, id, display); err != nil {
				return err
			}
		}
		if role != "" {
			if err := u.AgentTx().PutRole(ctx, id, role); err != nil {
				return err
			}
		}
		return u.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", id), Ev("au.agent_created", author))
	})
	return id, err
}

// Блокировка отзывает сессии; последнего администратора не отключить и не понизить. Роль и блокировка owner неизменны; агента администратором делает только owner.
func UpdateUser(ctx context.Context, units UserUnits, id int64, p UserPatch) error {
	if p.Role != nil && *p.Role != RoleAdmin && *p.Role != RoleMember {
		return i18n.Invalid("err.users.role")
	}
	return units.Write(ctx, func(u UserUnit) error {
		users := u.UserTx()
		cur, found, err := users.UserByID(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.user_id", id)
		}
		role, disabled := cur.Role, cur.Disabled
		newRole, newDis := role, disabled
		if p.Role != nil {
			newRole = *p.Role
		}
		if p.Disabled != nil {
			newDis = *p.Disabled
		}
		if cur.Kind == KindOwner && (newRole != role || newDis != disabled) {
			return i18n.Conflict("err.conflict.owner_account")
		}
		if cur.Kind == KindAgent && newRole == RoleAdmin && (role != RoleAdmin || disabled && !newDis) && !byOwner(ctx) {
			return i18n.Forbidden("err.users.agent_admin")
		}
		if role == RoleAdmin && !disabled && (newRole != RoleAdmin || newDis) {
			others, err := users.OtherAdmins(ctx, id)
			if err != nil {
				return err
			}
			if others == 0 {
				return i18n.Conflict("err.conflict.last_admin")
			}
		}
		if p.Name != nil {
			name, err := displayName(*p.Name)
			if err != nil {
				return err
			}
			if name == "" && cur.Kind == KindAgent {
				name = cur.Author
			}
			if err := users.SetUserName(ctx, id, name); err != nil {
				return err
			}
		}
		if p.Role != nil {
			if err := users.SetUserRole(ctx, id, newRole); err != nil {
				return err
			}
		}
		if p.Disabled != nil {
			if err := users.SetUserDisabled(ctx, id, newDis); err != nil {
				return err
			}
			if newDis {
				if err := u.SessionTx().DeleteUserSessions(ctx, id); err != nil {
					return err
				}
			}
		}
		if newRole != RoleAdmin || newDis {
			if err := setLauncher(ctx, u, AuditWho(ctx), cur, false, ""); err != nil {
				return err
			}
		}
		return u.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", id), Ev("au.user_changed", int(id), newRole, newDis))
	})
}

// Пустая роль снимает доступ.
func SetMember(ctx context.Context, units UserUnits, r UserRepo, checkProject func(context.Context, string) error, project string, userID int64, role string) error {
	if role != "" && role != RoleEditor && role != RoleViewer {
		return i18n.Invalid("err.users.project_role")
	}
	if err := checkProject(ctx, project); err != nil {
		return err
	}
	if _, err := LoadUser(ctx, r, userID); err != nil {
		return err
	}
	return units.Write(ctx, func(u UserUnit) error {
		if role != "" {
			cur, seen, err := u.UserTx().DirectMember(ctx, project, userID)
			if err != nil {
				return err
			}
			switch {
			case role == RoleViewer && cur == RoleKeyViewer,
				role == RoleEditor && (cur == RoleKeyDeveloper || cur == RoleKeyAdministrator):
				return nil
			// answering 200 without a change would look like a demotion that happened
			case cur != "" && role == seen, cur == RoleKeyContributor && role == RoleEditor:
				return i18n.Conflict("err.users.finer_role")
			}
		}
		if err := u.UserTx().ReplaceMember(ctx, project, userID, role); err != nil {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "project:"+project, Ev("au.user_access", int(userID), role))
	})
}

func OpenSession(ctx context.Context, units UserUnits, userID int64, byToken bool, issued, expires time.Time) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	err := units.Write(ctx, func(u UserUnit) error {
		if byToken {
			x, found, err := u.UserTx().UserByID(ctx, userID)
			if err != nil {
				return err
			}
			if !found || x.Kind == KindOwner && x.HasPassword {
				return ErrBadLogin
			}
		}
		on, err := SecondStepOn(ctx, u.SecondStepTx(), userID)
		if err != nil {
			return err
		}
		if on {
			return ErrSecondStep
		}
		s := u.SessionTx()
		if err := s.DeleteExpired(ctx, issued); err != nil {
			return err
		}
		return s.InsertSession(ctx, Session{ID: id, UserID: userID, CreatedAt: issued, ExpiresAt: expires})
	})
	return id, err
}

// Метка знакомого браузера — строка sessions с id не из hex: прекращаются все входы — прекращается и она. Входом не служит.
const knownMarkPrefix = "k"

func OpenKnownMark(ctx context.Context, units UserUnits, userID int64, replaced string, issued, expires time.Time) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := knownMarkPrefix + hex.EncodeToString(b)[1:]
	err := units.Write(ctx, func(u UserUnit) error {
		s := u.SessionTx()
		if replaced != "" {
			if err := s.DeleteSession(ctx, replaced); err != nil {
				return err
			}
		}
		if err := s.DeleteExpired(ctx, issued); err != nil {
			return err
		}
		return s.InsertSession(ctx, Session{ID: id, UserID: userID, CreatedAt: issued, ExpiresAt: expires})
	})
	return id, err
}

// Унесённая cookie после этого мертва.
func CloseSession(ctx context.Context, units UserUnits, id string) error {
	return units.Write(ctx, func(u UserUnit) error { return u.SessionTx().DeleteSession(ctx, id) })
}
