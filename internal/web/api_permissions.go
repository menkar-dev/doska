package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

// Только из интерфейса (cookie): иначе утёкший токен расширил бы себе доступ.
func (a *app) routesPermissions(mux *router) {
	mux.api("GET /roles", a.apiRoles)
	mux.api("POST /roles", a.apiRoleCreate)
	mux.api("PATCH /roles/{key}", a.apiRoleUpdate)
	mux.api("DELETE /roles/{key}", a.apiRoleDelete)
	mux.api("GET /groups", a.apiGroups)
	mux.api("POST /groups", a.apiGroupCreate)
	mux.api("PATCH /groups/{key}", a.apiGroupUpdate)
	mux.api("DELETE /groups/{key}", a.apiGroupDelete)
	mux.api("GET /permission-schemes", a.apiSchemes)
	mux.api("POST /permission-schemes", a.apiSchemeCreate)
	mux.api("PATCH /permission-schemes/{id}", a.apiSchemeUpdate)
	mux.api("DELETE /permission-schemes/{id}", a.apiSchemeDelete)
	mux.api("GET /projects/{key}/access", a.apiProjectAccess)
	mux.api("PUT /projects/{key}/access/scheme", a.apiProjectScheme)
	mux.api("PUT /projects/{key}/access/members", a.apiProjectMember)
}

func uiOnly(r *http.Request) error {
	if authOf(r) == viaBearer {
		return i18n.Forbidden("err.perm.ui_only")
	}
	return nil
}

var okReply = map[string]bool{"ok": true}

func (a *app) apiRoles(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	rs, err := a.svc.Permissions().Roles(r.Context())
	reply(w, r, http.StatusOK, map[string]any{"items": rs}, err)
}

func (a *app) apiRoleCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	x, err := a.svc.Permissions().CreateRole(r.Context(), service.RoleInputDTO{Key: in.Key, Name: in.Name})
	reply(w, r, http.StatusCreated, x, err)
}

func (a *app) apiRoleUpdate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	x, err := a.svc.Permissions().RenameRole(r.Context(), r.PathValue("key"), in.Name)
	reply(w, r, http.StatusOK, x, err)
}

func (a *app) apiRoleDelete(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	reply(w, r, http.StatusOK, okReply, a.svc.Permissions().DeleteRole(r.Context(), r.PathValue("key")))
}

func (a *app) apiGroups(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	gs, err := a.svc.Permissions().Groups(r.Context())
	reply(w, r, http.StatusOK, map[string]any{"items": gs}, err)
}

func (a *app) apiGroupCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key     string  `json:"key"`
		Name    string  `json:"name"`
		Members []int64 `json:"members"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	x, err := a.svc.Permissions().CreateGroup(r.Context(), service.GroupInputDTO{Key: in.Key, Name: in.Name, Members: in.Members})
	reply(w, r, http.StatusCreated, x, err)
}

// состав целиком
func (a *app) apiGroupUpdate(w http.ResponseWriter, r *http.Request) {
	var in service.GroupPatchDTO
	if !adminJSON(w, r, &in) {
		return
	}
	x, err := a.svc.Permissions().UpdateGroup(r.Context(), r.PathValue("key"), in)
	reply(w, r, http.StatusOK, x, err)
}

func (a *app) apiGroupDelete(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	reply(w, r, http.StatusOK, okReply, a.svc.Permissions().DeleteGroup(r.Context(), r.PathValue("key")))
}

func (a *app) apiSchemes(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	xs, err := a.svc.Permissions().Schemes(r.Context())
	reply(w, r, http.StatusOK, map[string]any{"items": xs}, err)
}

func (a *app) apiSchemeCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name   string              `json:"name"`
		Grants map[string][]string `json:"grants"`
	}
	if !adminJSON(w, r, &in) {
		return
	}
	x, err := a.svc.Permissions().CreateScheme(r.Context(), service.SchemeInputDTO{Name: in.Name, Grants: in.Grants})
	reply(w, r, http.StatusCreated, x, err)
}

func schemeID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, i18n.Invalid("err.perm.bad_scheme", r.PathValue("id"))
	}
	return id, nil
}

// выдача целиком
func (a *app) apiSchemeUpdate(w http.ResponseWriter, r *http.Request) {
	var in service.SchemePatchDTO
	if !adminJSON(w, r, &in) {
		return
	}
	id, err := schemeID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	x, err := a.svc.Permissions().UpdateScheme(r.Context(), id, in)
	reply(w, r, http.StatusOK, x, err)
}

func (a *app) apiSchemeDelete(w http.ResponseWriter, r *http.Request) {
	if err := cookieAdmin(r); err != nil {
		writeErr(w, r, err)
		return
	}
	id, err := schemeID(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	reply(w, r, http.StatusOK, okReply, a.svc.Permissions().DeleteScheme(r.Context(), id))
}

// 0 — схема по умолчанию
func (a *app) apiProjectAccess(w http.ResponseWriter, r *http.Request) {
	if err := uiOnly(r); err != nil {
		writeErr(w, r, err)
		return
	}
	x, err := a.svc.Permissions().ProjectAccess(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, x, err)
}

// 0 возвращает схему по умолчанию
func (a *app) apiProjectScheme(w http.ResponseWriter, r *http.Request) {
	var in service.ProjectSchemeInputDTO
	if !adminJSON(w, r, &in) {
		return
	}
	p, err := a.svc.Permissions().SetProjectScheme(r.Context(), r.PathValue("key"), in)
	replyRights(w, r, p, err)
}

// пустая роль снимает участие
func (a *app) apiProjectMember(w http.ResponseWriter, r *http.Request) {
	if err := uiOnly(r); err != nil {
		writeErr(w, r, err)
		return
	}
	var in service.ProjectMemberInputDTO
	if err := readJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p, err := a.svc.Permissions().SetProjectMember(r.Context(), r.PathValue("key"), in)
	replyRights(w, r, p, err)
}

// a dry run answers with its preview, a save with ok
func replyRights(w http.ResponseWriter, r *http.Request, p *service.RightsPreviewDTO, err error) {
	if p != nil {
		reply(w, r, http.StatusOK, p, err)
		return
	}
	reply(w, r, http.StatusOK, okReply, err)
}

// false — ответ уже записан
func adminJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	err := cookieAdmin(r)
	if err == nil {
		err = readJSON(r, v)
	}
	if err != nil {
		writeErr(w, r, err)
		return false
	}
	return true
}
