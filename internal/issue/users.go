package issue

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Пользователи, пароли и участники проектов: что допустимо и какой отказ за что. Строки пишет хранилище за
// UserTx; хэш пароля считает порт (это работа процессора, не правило), правило — какой пароль годится.

const (
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleEditor = "editor"
	RoleViewer = "viewer"

	// bcrypt смотрит только первые 72 байта: длиннее — отказ, а не молчаливое усечение.
	MaxPassword = 72
	MinPassword = 8
)

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// NormUsername — имя для входа в каноническом виде: без пробелов по краям и в нижнем регистре.
func NormUsername(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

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

// CheckPassword — пароль годится по длине.
func CheckPassword(pw string) error {
	if len(pw) < MinPassword {
		return i18n.Invalid("err.users.password_short", MinPassword)
	}
	if len(pw) > MaxPassword {
		return i18n.Invalid("err.users.password_long", MaxPassword)
	}
	return nil
}

// UserRepo — порт сценариев пользователей.
type UserRepo interface {
	RequireAdmin(ctx context.Context) error
	// Hash — хэш пароля для хранения; правила пароля проверены до него.
	Hash(pw string) (string, error)
	// Who — кто меняет настройки: вошедший или пусто (токен, CLI — владелец).
	Who(ctx context.Context) string
	// CheckProject и CheckUser — проект и пользователь существуют (иначе отказ «нет такого»).
	CheckProject(ctx context.Context, key string) error
	CheckUser(ctx context.Context, id int64) error
	// HasPassword — у пользователя задан пароль; нет такого — отказ «нет такого».
	HasPassword(ctx context.Context, username string) (bool, error)
	Write(ctx context.Context, fn func(UserTx) error) error
}

// UserTx — единица работы сценариев пользователей: чтения и записи строк, решений в них нет.
type UserTx interface {
	UsernameTaken(ctx context.Context, name string) (bool, error)
	// AuthorTaken — под этим именем уже пишет агент.
	AuthorTaken(ctx context.Context, name string) (bool, error)
	InsertUser(ctx context.Context, username, name, hash, role string) (int64, error)
	// UserState — роль и признак отключения; found == false, если пользователя нет.
	UserState(ctx context.Context, id int64) (role string, disabled, found bool, err error)
	// OtherAdmins — действующие администраторы, кроме except.
	OtherAdmins(ctx context.Context, except int64) (int, error)
	SetUserName(ctx context.Context, id int64, name string) error
	SetUserRole(ctx context.Context, id int64, role string) error
	SetUserDisabled(ctx context.Context, id int64, disabled bool) error
	RevokeSessions(ctx context.Context, id int64) error
	// SetPasswordHash — новый хэш пользователю по имени и отзыв всех его входов; found == false, если его нет.
	SetPasswordHash(ctx context.Context, username, hash string) (found bool, err error)
	// ReplaceMember задаёт роль в проекте; пустая снимает доступ.
	ReplaceMember(ctx context.Context, project string, user int64, role string) error
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

// CreateUser заводит пользователя и возвращает его номер; перечитывает вызывающий.
func CreateUser(ctx context.Context, r UserRepo, in UserInput) (int64, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return 0, err
	}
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
	if err := CheckPassword(in.Password); err != nil {
		return 0, err
	}
	hash, err := r.Hash(in.Password)
	if err != nil {
		return 0, err
	}
	var id int64
	err = r.Write(ctx, func(tx UserTx) error {
		taken, err := tx.UsernameTaken(ctx, name)
		if err != nil {
			return err
		}
		if taken {
			return i18n.Conflict("err.conflict.user_exists", name)
		}
		// Имя, под которым уже пишет агент, занимать нельзя: оно запёрлось бы для токена и
		// отдало бы пользователю чужие записи.
		if taken, err = tx.AuthorTaken(ctx, name); err != nil {
			return err
		}
		if taken {
			return i18n.Conflict("err.conflict.name_is_author", name)
		}
		if id, err = tx.InsertUser(ctx, name, strings.TrimSpace(in.Name), hash, role); err != nil {
			return err
		}
		return tx.Audit(ctx, r.Who(ctx), "user:"+name, Ev("au.user_created", name, role))
	})
	return id, err
}

// SetPassword меняет пароль и гасит все входы пользователя. Права не проверяет: им пользуются и свой пароль,
// и запуск (-set-password), и администратор через интерфейс (его право — на входе).
func SetPassword(ctx context.Context, r UserRepo, username, pw string) error {
	if err := CheckPassword(pw); err != nil {
		return err
	}
	hash, err := r.Hash(pw)
	if err != nil {
		return err
	}
	name := NormUsername(username)
	return r.Write(ctx, func(tx UserTx) error {
		found, err := tx.SetPasswordHash(ctx, name, hash)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.user", username)
		}
		return tx.Audit(ctx, r.Who(ctx), "user:"+name, Ev("au.user_password", name))
	})
}

// SeedOwnerPassword задаёт пароль owner из окружения один раз: если пароль уже есть, не трогает.
func SeedOwnerPassword(ctx context.Context, r UserRepo, owner, pw string) (bool, error) {
	has, err := r.HasPassword(ctx, owner)
	if err != nil || has || pw == "" {
		return false, err
	}
	return true, SetPassword(ctx, r, owner, pw)
}

// UpdateUser меняет имя, роль, блокировку. Блокировка отзывает сессии; последнего действующего администратора
// не отключить и не понизить.
func UpdateUser(ctx context.Context, r UserRepo, id int64, p UserPatch) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	if p.Role != nil && *p.Role != RoleAdmin && *p.Role != RoleMember {
		return i18n.Invalid("err.users.role")
	}
	return r.Write(ctx, func(tx UserTx) error {
		role, disabled, found, err := tx.UserState(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.user_id", id)
		}
		newRole, newDis := role, disabled
		if p.Role != nil {
			newRole = *p.Role
		}
		if p.Disabled != nil {
			newDis = *p.Disabled
		}
		if role == RoleAdmin && !disabled && (newRole != RoleAdmin || newDis) {
			others, err := tx.OtherAdmins(ctx, id)
			if err != nil {
				return err
			}
			if others == 0 {
				return i18n.Conflict("err.conflict.last_admin")
			}
		}
		if p.Name != nil {
			if err := tx.SetUserName(ctx, id, strings.TrimSpace(*p.Name)); err != nil {
				return err
			}
		}
		if p.Role != nil {
			if err := tx.SetUserRole(ctx, id, newRole); err != nil {
				return err
			}
		}
		if p.Disabled != nil {
			if err := tx.SetUserDisabled(ctx, id, newDis); err != nil {
				return err
			}
			if newDis {
				if err := tx.RevokeSessions(ctx, id); err != nil {
					return err
				}
			}
		}
		return tx.Audit(ctx, r.Who(ctx), fmt.Sprintf("user:%d", id), Ev("au.user_changed", int(id), newRole, newDis))
	})
}

// SetMember задаёт роль пользователя в проекте; пустая роль снимает доступ.
func SetMember(ctx context.Context, r UserRepo, project string, userID int64, role string) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	if role != "" && role != RoleEditor && role != RoleViewer {
		return i18n.Invalid("err.users.project_role")
	}
	if err := r.CheckProject(ctx, project); err != nil {
		return err
	}
	if err := r.CheckUser(ctx, userID); err != nil {
		return err
	}
	return r.Write(ctx, func(tx UserTx) error {
		if err := tx.ReplaceMember(ctx, project, userID, role); err != nil {
			return err
		}
		return tx.Audit(ctx, r.Who(ctx), "project:"+project, Ev("au.user_access", int(userID), role))
	})
}
