package issue

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Нет в контексте у общего токена, открытого loopback и внутренних вызовов: они видят всё.
type Principal struct {
	UserID int64
	Name   string
	// у агента — его имя, а не логин
	Author string
	Admin  bool
	Owner  bool
	Rights *Rights
	// Только для принципала без Rights (тестовые помощники).
	Roles map[string]string
}

type PrincipalKey struct{}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, PrincipalKey{}, p)
}

func PrincipalOf(ctx context.Context) *Principal {
	p, _ := ctx.Value(PrincipalKey{}).(*Principal)
	return p
}

// Задачи без проекта видны каждому.
func (p *Principal) CanSee(project string) bool { return p.Can(PermBrowse, project) }

// Тогда не нужны ни условие видимости, ни скрытие событий.
func (p *Principal) SeesAll() bool {
	return p == nil || p.Admin || (p.Rights != nil && p.Rights.SeesAll())
}

func (p *Principal) CanWrite(project string) bool { return p.Can(PermEdit, project) }

var legacyPerms = map[string][]string{
	RoleEditor: {PermBrowse, PermCreate, PermEdit, PermAssign, PermTake, PermPlan, PermTransition, PermComment},
	RoleViewer: {PermBrowse},
}

// без принципала проверок нет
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

// CanOwn: would perm pass on an issue of project assigned to p.
func (p *Principal) CanOwn(perm, project string) bool {
	return p != nil && p.UserID != 0 && p.Rights.Own(perm, project)
}

// CanAuthor: would perm pass on an issue of project created by p.
func (p *Principal) CanAuthor(perm, project string) bool {
	return p != nil && p.UserID != 0 && p.Rights.Authored(perm, project)
}

// CanOn answers for one issue; assignee and author are its linked accounts, 0 for none.
func (p *Principal) CanOn(perm, project string, assignee, author int64) bool {
	return p.Can(perm, project) || assignee != 0 && p.CanOwn(perm, project) && assignee == p.UserID ||
		author != 0 && p.CanAuthor(perm, project) && author == p.UserID
}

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

// Невидимый — 404, без права — 403.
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

// nil — ограничения нет, пустой — не видно ничего.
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

type writerKey struct{}

// Вошедшим в интерфейс (PrincipalOf) такой агент не считается.
func WithWriter(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, writerKey{}, p)
}

// nil — проверок нет.
func WriterOf(ctx context.Context) *Principal {
	if p, _ := ctx.Value(writerKey{}).(*Principal); p != nil {
		return p
	}
	return PrincipalOf(ctx)
}

func SeesAll(ctx context.Context) bool { return WriterOf(ctx).SeesAll() }

func CanSee(ctx context.Context, project string) bool { return WriterOf(ctx).CanSee(project) }

// пусто — токен или CLI
func AuditWho(ctx context.Context) string {
	if p := PrincipalOf(ctx); p != nil {
		return p.Name
	}
	return ""
}
