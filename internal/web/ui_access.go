package web

import (
	"context"
	"html/template"
	"net/http"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/service"
)

// the server decides anyway
func (a *app) rightFuncs(ctx context.Context) template.FuncMap {
	p := service.PrincipalOf(ctx)
	return template.FuncMap{
		"can":    p.Can,
		"canOn":  p.CanOn,
		"canAny": p.Anywhere,
		// 0 asks whether one may create a sprint
		"canSprint":     func(id int64) bool { return a.svc.Sprints().CanManage(ctx, id) },
		"isOwner":       func() bool { return p == nil || p.Owner },
		"isGlobalAdmin": func() bool { return service.IsAdmin(ctx) },
		"isBuiltin":     service.BuiltinRole,
		"has":           func(xs []string, x string) bool { return slices.Contains(xs, x) },
	}
}

// without any of these the interface is read only
var writePerms = []string{service.PermCreate, service.PermEdit, service.PermAssign, service.PermTake, service.PermPlan, service.PermTransition, service.PermComment,
	service.PermDelete, service.PermManageSprints, service.PermAdminister}

// Rights on own issues count only once one exists, so a viewer without one sees a read-only board.
func (a *app) readOnly(ctx context.Context) bool {
	if slices.ContainsFunc(writePerms, service.PrincipalOf(ctx).Anywhere) {
		return false
	}
	own, err := a.svc.Tasks().HasOwnIssue(ctx)
	return err != nil || !own
}

// refused as not an administrator when none is left
func (a *app) settingsProjects(ctx context.Context) ([]*service.ProjectDTO, error) {
	all, err := a.svc.Projects().List(ctx, true)
	if err != nil || service.IsAdmin(ctx) {
		return all, err
	}
	p := service.PrincipalOf(ctx)
	var out []*service.ProjectDTO
	for _, x := range all {
		if p.Can(service.PermAdminister, x.Key) {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return nil, service.RequireAdmin(ctx)
	}
	return out, nil
}

type userRow struct {
	*service.UserDTO
	Seen string
	// the second step is on, and this viewer may reset it
	Second, Resettable bool
}

// owner has no tokens
func (u userRow) Tokens() bool { return u.Kind != service.KindOwner }

type agentRow struct {
	userRow
	A *service.AgentDTO
}

func (a *app) pageUsers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	all, err := a.svc.Users().List(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	seen, err := a.svc.Users().LastSeen(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	pool, err := a.svc.Agents().List(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	second, err := a.svc.SecondStep().Overview(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	facts := map[int64]*service.AgentDTO{}
	for _, x := range pool {
		facts[x.ID] = x
	}
	lease, err := a.svc.Agents().LeaseMinutes(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	var people []userRow
	// disabled users and aliases are folded away separately
	var agents, retired []agentRow
	for _, u := range all {
		p := service.PrincipalOf(ctx)
		row := userRow{UserDTO: u, Seen: seen[u.ID], Second: second.On[u.ID],
			Resettable: second.On[u.ID] && u.Kind == service.KindHuman && p != nil && p.UserID != u.ID}
		if u.Kind != service.KindAgent {
			people = append(people, row)
			continue
		}
		x := facts[u.ID]
		if x == nil {
			continue
		}
		if u.Disabled || x.AliasOf != "" {
			retired = append(retired, agentRow{row, x})
		} else {
			agents = append(agents, agentRow{row, x})
		}
	}
	for _, list := range [][]agentRow{agents, retired} {
		slices.SortFunc(list, func(a, b agentRow) int { return strings.Compare(a.Author, b.Author) })
	}
	roles, err := a.svc.Permissions().Roles(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	var usage []*service.LegacyUseDTO
	if a.sharedMode != "" {
		if usage, err = a.svc.Tokens().LegacyUsage(ctx); err != nil {
			uiErr(w, r, err)
			return
		}
	}
	c := a.common(r, "settings", "title.users")
	c.Scripts = []string{"/static/tokens.js", "/static/users.js"}
	a.render(w, r, a.pg(r).users, struct {
		common
		People  []userRow
		Agents  []agentRow
		Retired []agentRow
		Lease   int
		Roles   []*service.RoleDTO
		// empty: no token
		SharedMode  string
		SharedUsage []*service.LegacyUseDTO
		SharedAll   string
		// an external host name without HTTPS_ONLY
		PlainExternal  bool
		SecondShown    bool
		SecondRequired bool
		KeyMissing     bool
		KeyChanged     bool
	}{c, people, agents, retired, lease, roles, string(a.sharedMode), usage, service.LegacyAll, a.plainExternal, second.Shown, second.Required, second.KeyMissing, second.KeyChanged})
}

type schemeRow struct {
	*service.SchemeDTO
	Projects []*service.ProjectDTO // the default scheme also lists projects without one
}

func (a *app) pagePermissions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := a.svc.Users().List(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	perms := a.svc.Permissions()
	roles, err := perms.Roles(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	groups, err := perms.Groups(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	schemes, err := perms.Schemes(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	projects, err := a.svc.Projects().List(ctx, true)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	schemeOf, err := perms.SchemeOfProjects(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	used := map[int64][]*service.ProjectDTO{}
	for _, p := range projects {
		used[schemeOf[p.Key]] = append(used[schemeOf[p.Key]], p)
	}
	rows := make([]schemeRow, len(schemes))
	for i, s := range schemes {
		rows[i] = schemeRow{SchemeDTO: s, Projects: used[s.ID]}
	}
	c := a.common(r, "settings", "title.permissions")
	c.Scripts = []string{"/static/permissions.js"}
	a.render(w, r, a.pg(r).permissions, struct {
		common
		Roles   []*service.RoleDTO
		Groups  []*service.GroupDTO
		Schemes []schemeRow
		Perms   []string
		Users   []*service.UserDTO
		Own     []string // the rights @assignee and @author may get
	}{c, roles, groups, rows, service.Permissions(), users, service.OwnPermissions()})
}

func (a *app) pageAccount(w http.ResponseWriter, r *http.Request) {
	c := a.common(r, "account", "title.account")
	c.Scripts = []string{"/static/tokens.js", "/static/users.js"}
	data := struct {
		common
		UserID      int64
		Tokens      bool
		MinPassword int
		SecondStep  *service.SecondStepDTO
	}{common: c, MinPassword: service.MinPassword}
	if p := service.PrincipalOf(r.Context()); p != nil {
		data.UserID, data.Tokens = p.UserID, !p.Owner && p.UserID != 0
		if p.Admin || p.Owner {
			data.MinPassword = service.MinAdminPassword
		}
		if p.UserID != 0 {
			st, err := a.svc.SecondStep().Status(r.Context())
			if err != nil {
				uiErr(w, r, err)
				return
			}
			if st.Shown {
				data.SecondStep = st
			}
		}
	}
	a.render(w, r, a.pg(r).account, data)
}
