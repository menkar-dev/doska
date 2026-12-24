package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

// cookieAdmin — управление пользователями только администратору в интерфейсе: общий токен
// агентов им не пользуется (иначе он сбросил бы пароль человека и вошёл им).
func cookieAdmin(r *http.Request) error {
	if authOf(r) == viaBearer {
		return i18n.Forbidden("err.users.admin_only_ui")
	}
	return service.RequireAdmin(r.Context())
}

// REST пользователей и участников проектов (DOSKA-174). Всё, кроме смены своего пароля,
// — администратору; ни пароль, ни хэш в ответы не попадают (User хэша не содержит).
func (a *app) routesUsers(mux *router) {
	mux.api("GET /users", a.apiUsers)
	mux.api("POST /users", a.apiUserCreate)
	mux.api("PATCH /users/{id}", a.apiUserUpdate)
	mux.api("POST /users/{id}/password", a.apiUserPassword)
	mux.api("GET /projects/{key}/members", a.apiMembers)
	mux.api("PUT /projects/{key}/members", a.apiMemberSet)
	mux.api("POST /account/password", a.apiOwnPassword)
	mux.api("GET /users/{id}/identities", a.apiIdentities)
	mux.api("POST /users/{id}/identities", a.apiIdentityBind)
	mux.api("DELETE /users/{id}/identities", a.apiIdentityUnbind)
	mux.api("GET /users/{id}/tokens", a.apiTokens)
	mux.api("POST /users/{id}/tokens", a.apiTokenIssue)
	mux.api("DELETE /users/{id}/tokens/{tid}", a.apiTokenRevoke)
	mux.api("GET /admin/legacy-usage", a.apiLegacyUsage)
}

func (a *app) apiUsers(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	ss := newSorts("username", func(x *service.UserDTO) []string { return []string{ks(x.Username)} }).
		add("-username", func(x *service.UserDTO) []string { return []string{ksd(ks(x.Username))} }).
		add("name", func(x *service.UserDTO) []string { return []string{ks(x.Name)} }).
		add("id", func(x *service.UserDTO) []string { return nil })
	listPage(w, r, ss, func(x *service.UserDTO) string { return itoa(x.ID) },
		func() ([]*service.UserDTO, error) { return a.svc.Users().List(r.Context()) }, nil)
}

type userReq struct {
	Kind     string `json:"kind"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Password string `json:"password"`
	Role     string `json:"role"`
	// AgentRole — роль агента в пуле.
	AgentRole string `json:"agent_role"`
}

// identityTarget — администратор в интерфейсе и номер пользователя из пути.
func identityTarget(r *http.Request) (int64, error) {
	if err := cookieAdmin(r); err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, i18n.Invalid("err.users.bad_number", r.PathValue("id"))
	}
	return id, nil
}

func (a *app) apiIdentities(w http.ResponseWriter, r *http.Request) {
	id, err := identityTarget(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := a.svc.Users().Identities(r.Context(), id)
	reply(w, r, http.StatusOK, out, err)
}

// POST /api/users/{id}/identities {"provider","subject"} — первая привязка внешнего входа.
func (a *app) apiIdentityBind(w http.ResponseWriter, r *http.Request) {
	id, err := identityTarget(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		Provider string `json:"provider"`
		Subject  string `json:"subject"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	reply(w, r, http.StatusOK, okReply, a.svc.Users().BindIdentity(r.Context(), id, in.Provider, in.Subject))
}

// DELETE /api/users/{id}/identities?provider=&subject=
func (a *app) apiIdentityUnbind(w http.ResponseWriter, r *http.Request) {
	id, err := identityTarget(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	q := r.URL.Query()
	reply(w, r, http.StatusOK, okReply, a.svc.Users().UnbindIdentity(r.Context(), id, q.Get("provider"), q.Get("subject")))
}

// POST /api/users {"username","name","password","role"} — человек; {"kind":"agent","name"} — сервисная учётка агента.
func (a *app) apiUserCreate(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	var in userReq
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	switch in.Kind {
	case "", service.KindHuman:
	case service.KindAgent:
		if in.Password != "" || in.Username != "" || (in.Role != "" && in.Role != service.RoleMember) {
			writeErr(w, r, i18n.Invalid("err.users.agent_fields"))
			return
		}
		u, err := a.svc.Users().CreateAgent(r.Context(), in.Name, in.AgentRole)
		reply(w, r, http.StatusCreated, u, err)
		return
	default:
		writeErr(w, r, i18n.Invalid("err.users.kind", in.Kind))
		return
	}
	u, err := a.svc.Users().Create(r.Context(), service.UserInputDTO{Username: in.Username, Name: in.Name, Password: in.Password, Role: in.Role})
	reply(w, r, http.StatusCreated, u, err)
}

func (a *app) apiUserUpdate(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, r, i18n.Invalid("err.users.bad_number", r.PathValue("id")))
		return
	}
	var in struct {
		Name     *string `json:"name"`
		Role     *string `json:"role"`
		Disabled *bool   `json:"disabled"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	u, err := a.svc.Users().Update(r.Context(), id, service.UserPatchDTO{Name: in.Name, Role: in.Role, Disabled: in.Disabled})
	reply(w, r, http.StatusOK, u, err)
}

func (a *app) apiUserPassword(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, r, i18n.Invalid("err.users.bad_number", r.PathValue("id")))
		return
	}
	var in struct {
		Password     string `json:"password"`
		RevokeTokens *bool  `json:"revoke_tokens"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	u, err := a.svc.Users().ByID(r.Context(), id)
	if err == nil {
		err = a.svc.Users().SetPassword(r.Context(), u.Username, in.Password, revokeByDefault(in.RevokeTokens))
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

func (a *app) apiMembers(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	ss := newSorts("username", func(x *service.MemberDTO) []string { return []string{ks(x.Username)} }).
		add("-username", func(x *service.MemberDTO) []string { return []string{ksd(ks(x.Username))} }).
		add("role", func(x *service.MemberDTO) []string { return []string{x.Role} })
	listPage(w, r, ss, func(x *service.MemberDTO) string { return itoa(x.UserID) },
		func() ([]*service.MemberDTO, error) { return a.svc.Users().Members(r.Context(), r.PathValue("key")) }, nil)
}

// PUT /api/projects/{key}/members {"user_id", "role": "editor"|"viewer"|""} — пустая роль снимает доступ.
func (a *app) apiMemberSet(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		UserID int64  `json:"user_id"`
		Role   string `json:"role"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	err := a.svc.Users().SetMember(r.Context(), r.PathValue("key"), in.UserID, in.Role)
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

// revokeByDefault — смена пароля отзывает личные токены, пока клиент не отказался явно.
func revokeByDefault(v *bool) bool { return v == nil || *v }

// POST /api/account/password {"current","password","revoke_tokens"} — свой пароль; входы пользователя отзываются.
func (a *app) apiOwnPassword(w http.ResponseWriter, r *http.Request) {
	p := service.PrincipalOf(r.Context())
	if p == nil {
		writeErr(w, r, i18n.Invalid("err.users.password_signed_in"))
		return
	}
	var in struct {
		Current      string `json:"current"`
		Password     string `json:"password"`
		RevokeTokens *bool  `json:"revoke_tokens"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	key := "pw:" + p.Name
	if a.limiter != nil && !a.limiter.Acquire(key) {
		tooMany(w, r)
		return
	}
	if _, err := a.svc.Auth().Authenticate(r.Context(), p.Name, in.Current); err != nil {
		writeErr(w, r, i18n.Invalid("err.users.password_wrong"))
		return
	}
	if a.limiter != nil {
		a.limiter.Refund(key)
	}
	err := a.svc.Users().SetPassword(r.Context(), p.Name, in.Password, revokeByDefault(in.RevokeTokens))
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

// tokenOwner — номер пользователя из пути; токенами распоряжаются только из интерфейса: токен не выпускает
// и не отзывает токены (утёкший не продлил бы себя).
func tokenOwner(r *http.Request) (int64, error) {
	if authOf(r) == viaBearer {
		return 0, i18n.Forbidden("err.tokens.ui_only")
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, i18n.Invalid("err.users.bad_number", r.PathValue("id"))
	}
	return id, nil
}

func (a *app) apiTokens(w http.ResponseWriter, r *http.Request) {
	id, err := tokenOwner(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ts, err := a.svc.Tokens().List(r.Context(), id)
	reply(w, r, http.StatusOK, map[string]any{"items": ts}, err)
}

// POST /api/users/{id}/tokens {"name", "expires_at"} — ответ несёт токен целиком, один раз.
func (a *app) apiTokenIssue(w http.ResponseWriter, r *http.Request) {
	id, err := tokenOwner(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		Name      string `json:"name"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	t, err := a.svc.Tokens().Issue(r.Context(), id, service.TokenInputDTO{Name: in.Name, ExpiresAt: in.ExpiresAt})
	reply(w, r, http.StatusCreated, t, err)
}

func (a *app) apiTokenRevoke(w http.ResponseWriter, r *http.Request) {
	id, err := tokenOwner(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	tid, err := strconv.ParseInt(r.PathValue("tid"), 10, 64)
	if err != nil {
		writeErr(w, r, i18n.Invalid("err.tokens.bad_number", r.PathValue("tid")))
		return
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, a.svc.Tokens().Revoke(r.Context(), id, tid))
}

// GET /api/admin/legacy-usage — кто ещё ходит с общим токеном: по автору, с последним запросом.
func (a *app) apiLegacyUsage(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	us, err := a.svc.Tokens().LegacyUsage(r.Context())
	reply(w, r, http.StatusOK, map[string]any{"items": us}, err)
}
