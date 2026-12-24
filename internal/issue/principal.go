package issue

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Principal — кто выполняет запрос; модель прав читающего и пишущего. Его нет в контексте у общего токена, у открытого
// loopback и у внутренних вызовов: они видят всё. Принципал есть у каждого входа по cookie и у личного токена.
type Principal struct {
	UserID int64
	Name   string
	// Author — подпись пользователя в данных: у агента это его имя, а не логин.
	Author string
	Admin  bool
	// Owner — вошёл владелец (kind = owner): его записи подписываются Owner(), а не логином.
	Owner bool
	// Rights — права по схемам проектов: по ним решаются чтения (browse) и записи.
	Rights *Rights
	// Roles — проект -> editor|viewer: только для принципала без Rights (тестовые помощники), права выводятся
	// так, как их перенесла миграция ролей.
	Roles map[string]string
}

// PrincipalKey — ключ принципала в контексте; кладёт его адаптер аутентификации.
type PrincipalKey struct{}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, PrincipalKey{}, p)
}

func PrincipalOf(ctx context.Context) *Principal {
	p, _ := ctx.Value(PrincipalKey{}).(*Principal)
	return p
}

// CanSee — видит ли принципал проект (право browse); без принципала видно всё. Задачи без проекта видны каждому.
func (p *Principal) CanSee(project string) bool { return p.Can(PermBrowse, project) }

// SeesAll — от читающего ничего не скрыто: чтениям не нужны ни условие видимости, ни скрытие событий.
func (p *Principal) SeesAll() bool {
	return p == nil || p.Admin || (p.Rights != nil && p.Rights.SeesAll())
}

// CanWrite — правка полей задач проекта (право edit).
func (p *Principal) CanWrite(project string) bool { return p.Can(PermEdit, project) }

// legacyPerms — права прежних ролей участника, как их перенесла миграция ролей.
var legacyPerms = map[string][]string{
	RoleEditor: {PermBrowse, PermCreate, PermEdit, PermTransition, PermComment},
	RoleViewer: {PermBrowse},
}

// Can — право perm в проекте; без принципала проверок нет.
func (p *Principal) Can(perm, project string) bool {
	switch {
	case p == nil || p.Admin:
		return true
	case p.Rights == nil && project == NoProject:
		return perm == PermBrowse
	case p.Rights == nil:
		return slices.Contains(legacyPerms[p.Roles[project]], perm)
	}
	return p.Rights.Can(perm, project)
}

// Anywhere — право perm есть хотя бы в одном проекте.
func (p *Principal) Anywhere(perm string) bool {
	if p == nil || p.Admin {
		return true
	}
	if p.Rights != nil {
		return p.Rights.Anywhere(perm)
	}
	for k := range p.Roles {
		if p.Can(perm, k) {
			return true
		}
	}
	return false
}

// Require — запись с правом perm в проект: невидимый — 404, без права — 403 с именем права.
func (p *Principal) Require(perm, project string) error {
	if !p.CanSee(project) {
		return i18n.NotFound("err.nf.project", project)
	}
	if !p.Can(perm, project) {
		return ForbiddenPerm(perm, project)
	}
	return nil
}

func (p *Principal) IsAdmin() bool { return p == nil || p.Admin }

// VisibleKeys — ключи видимых проектов вместе с NoProject; nil — ограничения нет, пустой — не видно ничего.
func (p *Principal) VisibleKeys() []string {
	if p.SeesAll() {
		return nil
	}
	out := []string{}
	if p.Rights != nil {
		for k := range p.Rights.VisibleProjects() {
			out = append(out, k)
		}
	} else {
		out = append(out, NoProject)
		for k := range p.Roles {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// writerKey — агент по личному токену.
type writerKey struct{}

// WithWriter — агент по личному токену: чтения и записи — по его правам, но вошедшим в интерфейс (PrincipalOf) он
// не считается.
func WithWriter(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, writerKey{}, p)
}

// WriterOf — чьи права решают чтения и записи: агент из WithWriter, иначе принципал; nil — проверок нет
// (общий токен, открытый loopback, внутренние вызовы).
func WriterOf(ctx context.Context) *Principal {
	if p, _ := ctx.Value(writerKey{}).(*Principal); p != nil {
		return p
	}
	return PrincipalOf(ctx)
}

func SeesAll(ctx context.Context) bool { return WriterOf(ctx).SeesAll() }

func CanSee(ctx context.Context, project string) bool { return WriterOf(ctx).CanSee(project) }

// AuditWho — кто меняет настройки: вошедший или пусто (токен, CLI — «владелец»).
func AuditWho(ctx context.Context) string {
	if p := PrincipalOf(ctx); p != nil {
		return p.Name
	}
	return ""
}
