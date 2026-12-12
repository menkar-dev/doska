package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// cookieAdmin — управление пользователями только администратору в интерфейсе: общий токен
// агентов им не пользуется (иначе он сбросил бы пароль человека и вошёл им).
func cookieAdmin(r *http.Request) error {
	if authOf(r) == viaBearer {
		return i18n.Forbidden("err.users.admin_only_ui")
	}
	return store.RequireAdmin(r.Context())
}

// REST пользователей и участников проектов (DOSKA-174). Всё, кроме смены своего пароля,
// — администратору; ни пароль, ни хэш в ответы не попадают (User хэша не содержит).
func (a *app) routesUsers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/users", a.apiUsers)
	mux.HandleFunc("POST /api/users", a.apiUserCreate)
	mux.HandleFunc("PATCH /api/users/{id}", a.apiUserUpdate)
	mux.HandleFunc("POST /api/users/{id}/password", a.apiUserPassword)
	mux.HandleFunc("GET /api/projects/{key}/members", a.apiMembers)
	mux.HandleFunc("PUT /api/projects/{key}/members", a.apiMemberSet)
	mux.HandleFunc("POST /api/account/password", a.apiOwnPassword)
}

func (a *app) apiUsers(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	us, err := a.store.Users(r.Context())
	reply(w, r, http.StatusOK, map[string]any{"users": us}, err)
}

type userReq struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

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
	u, err := a.store.CreateUser(r.Context(), store.UserInput{Username: in.Username, Name: in.Name, Password: in.Password, Role: in.Role})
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
	u, err := a.store.UpdateUser(r.Context(), id, store.UserPatch{Name: in.Name, Role: in.Role, Disabled: in.Disabled})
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
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	u, err := a.store.UserByID(r.Context(), id)
	if err == nil {
		err = a.store.SetPassword(r.Context(), u.Username, in.Password)
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

func (a *app) apiMembers(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	ms, err := a.store.Members(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, map[string]any{"members": ms}, err)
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
	err := a.store.SetMember(r.Context(), r.PathValue("key"), in.UserID, in.Role)
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

// POST /api/account/password {"current","password"} — свой пароль; входы пользователя отзываются.
func (a *app) apiOwnPassword(w http.ResponseWriter, r *http.Request) {
	p := store.PrincipalOf(r.Context())
	if p == nil {
		writeErr(w, r, i18n.Invalid("err.users.password_signed_in"))
		return
	}
	var in struct {
		Current  string `json:"current"`
		Password string `json:"password"`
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
	if _, err := a.store.Authenticate(r.Context(), p.Name, in.Current); err != nil {
		writeErr(w, r, i18n.Invalid("err.users.password_wrong"))
		return
	}
	if a.limiter != nil {
		a.limiter.Refund(key)
	}
	err := a.store.SetPassword(r.Context(), p.Name, in.Password)
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}
