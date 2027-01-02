package issue

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The shared token, open loopback and internal calls have none in the context and see everything.
type Principal struct {
	UserID int64
	Name   string
	// for an agent its name, not a login
	Author string
	Admin  bool
	Owner  bool
	Rights *Rights
	// Only for a principal without Rights (test helpers).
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

// Issues without a project are visible to everyone.
func (p *Principal) CanSee(project string) bool { return p.Can(PermBrowse, project) }

// Then neither a visibility condition nor event hiding is needed.
func (p *Principal) SeesAll() bool {
	return p == nil || p.Admin || (p.Rights != nil && p.Rights.SeesAll())
}

func (p *Principal) CanWrite(project string) bool { return p.Can(PermEdit, project) }

var legacyPerms = map[string][]string{
	RoleEditor: {PermBrowse, PermCreate, PermEdit, PermAssign, PermTake, PermPlan, PermTransition, PermComment},
	RoleViewer: {PermBrowse},
}

// no principal means no checks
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

func (p *Principal) CanOwn(perm, project string) bool {
	return p != nil && p.UserID != 0 && p.Rights.Own(perm, project)
}

func (p *Principal) CanAuthor(perm, project string) bool {
	return p != nil && p.UserID != 0 && p.Rights.Authored(perm, project)
}

// assignee and author are the linked accounts of the issue, 0 for none.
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

// 404 if invisible, 403 without the permission.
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

// nil means unrestricted, empty means nothing is visible.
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

// Such an agent does not count as signed in to the UI (PrincipalOf).
func WithWriter(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, writerKey{}, p)
}

// nil means no checks.
func WriterOf(ctx context.Context) *Principal {
	if p, _ := ctx.Value(writerKey{}).(*Principal); p != nil {
		return p
	}
	return PrincipalOf(ctx)
}

func SeesAll(ctx context.Context) bool { return WriterOf(ctx).SeesAll() }

func CanSee(ctx context.Context, project string) bool { return WriterOf(ctx).CanSee(project) }

// empty for the token or the CLI
func AuditWho(ctx context.Context) string {
	if p := PrincipalOf(ctx); p != nil {
		return p.Name
	}
	return ""
}
