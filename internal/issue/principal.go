package issue

import "context"

// Principal — кто выполняет запрос; модель прав читающего и пишущего. Его нет в контексте у токена, у открытого
// loopback и у внутренних вызовов: они видят всё. Принципал есть у каждого входа по cookie.
type Principal struct {
	UserID int64
	Name   string
	Admin  bool
	// Owner — вошёл владелец (kind = owner): его записи подписываются Owner(), а не логином.
	Owner bool
	Roles map[string]string // проект -> editor|viewer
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

func (p *Principal) CanWrite(project string) bool {
	return p == nil || p.Admin || p.Roles[project] == RoleEditor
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

// RequireWrite — 404 для невидимого проекта, 403 для читателя.
func (p *Principal) RequireWrite(project string) error {
	return RequireWrite(p.CanSee(project), p.CanWrite(project), project)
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
