package web

import (
	"context"
	"html/template"
	"net/http"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/service"
)

// rightFuncs — права смотрящего для шаблонов: по ним прячутся кнопки. Решает всё равно сервер.
func (a *app) rightFuncs(ctx context.Context) template.FuncMap {
	p := service.PrincipalOf(ctx)
	return template.FuncMap{
		"can":    p.Can,
		"canAny": p.Anywhere,
		// canSprint — управляет ли смотрящий спринтом; 0 — вправе ли завести новый.
		"canSprint":     func(id int64) bool { return a.svc.Sprints().CanManage(ctx, id) },
		"isOwner":       func() bool { return p == nil || p.Owner },
		"isGlobalAdmin": func() bool { return service.IsAdmin(ctx) },
		"isBuiltin":     service.BuiltinRole,
		"has":           func(xs []string, x string) bool { return slices.Contains(xs, x) },
	}
}

// writePerms — права, без единого из которых интерфейс работает только на чтение.
var writePerms = []string{service.PermCreate, service.PermEdit, service.PermTransition, service.PermComment,
	service.PermDelete, service.PermManageSprints, service.PermAdminister}

func readOnly(ctx context.Context) bool {
	return !slices.ContainsFunc(writePerms, service.PrincipalOf(ctx).Anywhere)
}

// settingsProjects — проекты, настройки которых открыты смотрящему; ни одного — отказ как не администратору.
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
}

// Tokens — у владельца токенов не бывает.
func (u userRow) Tokens() bool { return u.Kind != service.KindOwner }

// agentRow — строка агента: пользователь и сведения пула.
type agentRow struct {
	userRow
	A *service.AgentDTO
}

// pageUsers — справочник: люди и агенты (только администратор).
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
	// Отключённые и псевдонимы свёрнуты отдельно.
	var agents, retired []agentRow
	for _, u := range all {
		row := userRow{UserDTO: u, Seen: seen[u.ID]}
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
	// Логин агента служебный: по порядку — имя.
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
		// Общий токен: режим (пусто — токена нет), учёт и имя строки «все запросы».
		SharedMode  string
		SharedUsage []*service.LegacyUseDTO
		SharedAll   string
		// Внешнее имя без HTTPS_ONLY — предупреждение.
		PlainExternal bool
	}{c, people, agents, retired, lease, roles, string(a.sharedMode), usage, service.LegacyAll, a.plainExternal})
}

type schemeRow struct {
	*service.SchemeDTO
	Projects []*service.ProjectDTO // с этой схемой; у схемы по умолчанию — и проекты без своей
}

// pagePermissions — роли, группы и схемы прав (только администратор).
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
	}{c, roles, groups, rows, service.Permissions(), users})
}

// pageAccount — свой пароль, токены и язык.
func (a *app) pageAccount(w http.ResponseWriter, r *http.Request) {
	c := a.common(r, "account", "title.account")
	c.Scripts = []string{"/static/tokens.js", "/static/users.js"}
	data := struct {
		common
		UserID      int64
		Tokens      bool
		MinPassword int
	}{common: c, MinPassword: service.MinPassword}
	if p := service.PrincipalOf(r.Context()); p != nil {
		data.UserID, data.Tokens = p.UserID, !p.Owner && p.UserID != 0
		if p.Admin || p.Owner {
			data.MinPassword = service.MinAdminPassword
		}
	}
	a.render(w, r, a.pg(r).account, data)
}
