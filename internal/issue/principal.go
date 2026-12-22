package issue

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Principal — кто выполняет запрос; модель прав читающего и пишущего. Его нет в контексте у токена, у открытого
// loopback и у внутренних вызовов: они видят всё. Принципал есть у каждого входа по cookie.
type Principal struct {
	UserID int64
	Name   string
	Admin  bool
	// Owner — вошёл владелец (kind = owner): его записи подписываются Owner(), а не логином.
	Owner bool
	Roles map[string]string // проект -> editor|viewer: видимость чтений
	// Rights — права по схемам проектов: по ним решаются записи. nil — собран без них (тестовые помощники):
	// права выводятся из Roles так, как их перенесла миграция ролей.
	Rights *Rights
	// ReadAll — чтения не фильтруются (агент по личному токену): видимость для записи решают только Rights.
	ReadAll bool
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

// CanSee — видит ли принципал проект; без принципала видно всё. Задача без проекта — только администратору.
func (p *Principal) CanSee(project string) bool {
	return p == nil || p.Admin || p.Roles[project] != ""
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
	case p.Rights == nil:
		return slices.Contains(legacyPerms[p.Roles[project]], perm)
	}
	return p.Rights.Can(perm, project)
}

// CanAnywhere — право perm есть хотя бы в одном проекте.
func (p *Principal) CanAnywhere(perm string) bool {
	if p.IsAdmin() {
		return true
	}
	if p.Rights != nil {
		return p.Rights.Anywhere(perm)
	}
	for project := range p.Roles {
		if p.Can(perm, project) {
			return true
		}
	}
	return false
}

// Sees — видна ли запись в проект: по browse и, пока чтения фильтруются по Roles, ещё и по ним, иначе отказ записи
// выдал бы то, что чтение прячет.
func (p *Principal) Sees(project string) bool {
	if p == nil || p.Admin {
		return true
	}
	return p.Can(PermBrowse, project) && (p.ReadAll || p.Roles[project] != "")
}

// Require — запись с правом perm в проект: невидимый — 404, без права — 403 с именем права.
func (p *Principal) Require(perm, project string) error {
	if !p.Sees(project) {
		return i18n.NotFound("err.nf.project", project)
	}
	if !p.Can(perm, project) {
		return ForbiddenPerm(perm, project)
	}
	return nil
}

func (p *Principal) IsAdmin() bool { return p == nil || p.Admin }

// VisibleKeys — ключи видимых проектов; nil — ограничения нет.
func (p *Principal) VisibleKeys() []string {
	if p == nil || p.Admin {
		return nil
	}
	out := make([]string, 0, len(p.Roles))
	for k := range p.Roles {
		out = append(out, k)
	}
	return out
}

// writerKey — пишущий, у которого чтения не фильтруются (агент по личному токену).
type writerKey struct{}

// WithWriter — пишущий без принципала чтений: его записи проверяются по правам, чтения — нет.
func WithWriter(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, writerKey{}, p)
}

// WriterOf — чьи права проверяют записи: пишущий из WithWriter, иначе принципал; nil — проверок нет
// (общий токен, открытый loopback, внутренние вызовы).
func WriterOf(ctx context.Context) *Principal {
	if p, _ := ctx.Value(writerKey{}).(*Principal); p != nil {
		return p
	}
	return PrincipalOf(ctx)
}

func IsAdmin(ctx context.Context) bool { return PrincipalOf(ctx).IsAdmin() }

func CanSee(ctx context.Context, project string) bool { return PrincipalOf(ctx).CanSee(project) }

// AuditWho — кто меняет настройки: вошедший или пусто (токен, CLI — «владелец»).
func AuditWho(ctx context.Context) string {
	if p := PrincipalOf(ctx); p != nil {
		return p.Name
	}
	return ""
}
