package issue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Пользователи, пароли, участники проектов и входы: что допустимо и какой отказ за что. Права проверяет сервис до
// вызова; хэш считает порт PasswordHasher, правило — какой пароль годится (CheckPassword).

// CreateUser заводит пользователя и возвращает его номер; перечитывает вызывающий.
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
		// Имя, под которым уже пишет агент, занимать нельзя: оно запёрлось бы для токена и
		// отдало бы пользователю чужие записи.
		if taken, err = users.AuthorTaken(ctx, name); err != nil {
			return err
		}
		if taken {
			return i18n.Conflict("err.conflict.name_is_author", name)
		}
		if id, err = users.InsertUser(ctx, name, strings.TrimSpace(in.Name), hash, role); err != nil {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "user:"+name, Ev("au.user_created", name, role))
	})
	return id, err
}

// byOwner — запрос вошедшего владельца.
func byOwner(ctx context.Context) bool {
	p := PrincipalOf(ctx)
	return p != nil && p.Owner
}

// SetPassword меняет пароль, гасит все входы пользователя и, если revokeTokens, отзывает его личные токены.
// Право администратора проверяет вход. Здесь — чей пароль нельзя менять и администратору: владельца меняет только он
// сам, и не первый: пока пароля нет, владельцем входит любой, у кого общий токен. У агента пароля не бывает.
func SetPassword(ctx context.Context, units UserUnits, h PasswordHasher, username, pw string, revokeTokens bool) error {
	return setPassword(ctx, units, h, username, pw, revokeTokens, false)
}

// SetPasswordOnServer — пароль с машины доски (-set-password, DOSKA_ADMIN_PASSWORD): годится и для первого пароля владельца.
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

// SeedOwnerPassword задаёт пароль владельца из окружения один раз: если пароль уже есть, не трогает.
func SeedOwnerPassword(ctx context.Context, units UserUnits, r UserRepo, h PasswordHasher, pw string) (bool, error) {
	o, err := LoadOwner(ctx, r)
	if err != nil || o.HasPassword || pw == "" {
		return false, err
	}
	return true, SetPasswordOnServer(ctx, units, h, o.Username, pw, true)
}

// EnsureOwner заводит владельца (администратор без пароля), если строки kind = owner нет, и запоминает его
// подпись (SetOwner). Войти им без пароля можно только токеном сервиса, либо сразу с DOSKA_ADMIN_PASSWORD.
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

// maxAuthor — потолок имени подписи агента (как у прочих коротких полей).
const maxAuthor = 200

// CreateAgent заводит сервисную учётку агента и возвращает её номер. Входа и пароля у неё нет: агент пишет по личному
// токену. В уже заведённых проектах роль ей выдают отдельно; в новых она, как все агенты, сразу Developer (CreateProject).
func CreateAgent(ctx context.Context, units UserUnits, author, role string) (int64, error) {
	author, role = strings.TrimSpace(author), strings.ToLower(strings.TrimSpace(role))
	if role != "" && !agentRoleRE.MatchString(role) {
		return 0, i18n.Invalid("err.agents.role")
	}
	if author == "" || len(author) > maxAuthor {
		return 0, i18n.Invalid("err.users.agent_name")
	}
	var id int64
	err := units.Write(ctx, func(u UserUnit) error {
		users := u.UserTx()
		// Имя человека в другом регистре — тоже занято: подписи агента и человека не должны путаться.
		_, taken, err := users.UserByName(ctx, NormUsername(author))
		if err != nil {
			return err
		}
		created := false
		if !taken && NormAssignee(author) != Owner() {
			if id, created, err = users.InsertAgent(ctx, author); err != nil {
				return err
			}
		}
		if !created {
			return i18n.Conflict("err.conflict.user_exists", author)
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

// UpdateUser меняет имя, роль, блокировку. Блокировка отзывает сессии; последнего действующего администратора
// не отключить и не понизить. Роль и блокировка владельца неизменны; агента администратором делает только владелец.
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
			if err := users.SetUserName(ctx, id, strings.TrimSpace(*p.Name)); err != nil {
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
		if newRole != RoleAdmin || newDis { // вернут роль или включат — запускать снова разрешает владелец
			if err := setLauncher(ctx, u, AuditWho(ctx), cur, false, ""); err != nil {
				return err
			}
		}
		return u.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", id), Ev("au.user_changed", int(id), newRole, newDis))
	})
}

// SetMember задаёт роль пользователя в проекте; пустая роль снимает доступ. checkProject — «проект есть и виден».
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
		if err := u.UserTx().ReplaceMember(ctx, project, userID, role); err != nil {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "project:"+project, Ev("au.user_access", int(userID), role))
	})
}

// OpenSession заводит вход пользователя и возвращает его номер; заодно убирает истёкшие. byToken — вход владельца по
// общему токену: пароль могли задать после проверки токена, поэтому он сверяется ещё раз той же транзакцией.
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
		s := u.SessionTx()
		if err := s.DeleteExpired(ctx, issued); err != nil {
			return err
		}
		return s.InsertSession(ctx, Session{ID: id, UserID: userID, CreatedAt: issued, ExpiresAt: expires})
	})
	return id, err
}

// CloseSession отзывает вход: унесённая cookie после этого мертва.
func CloseSession(ctx context.Context, units UserUnits, id string) error {
	return units.Write(ctx, func(u UserUnit) error { return u.SessionTx().DeleteSession(ctx, id) })
}
