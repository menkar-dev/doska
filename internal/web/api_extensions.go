package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

// room for a 1 MB package in base64
const extensionBodyMax = 2 << 20

func (a *app) routesExtensions(mux *router) {
	mux.api("GET /extensions", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.svc.Extensions().List(r.Context())
		reply(w, r, http.StatusOK, map[string]any{"extensions": v, "all_off": a.svc.Extensions().AllOff()}, err)
	})
	mux.api("POST /extensions", a.apiExtensionInstall)
	mux.api("GET /extensions/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.svc.Extensions().Get(r.Context(), r.PathValue("id"))
		reply(w, r, http.StatusOK, v, err)
	})
	mux.api("PUT /extensions/{id}", a.apiExtensionChange)
	mux.api("DELETE /extensions/{id}", func(w http.ResponseWriter, r *http.Request) {
		err := a.svc.Extensions().Remove(r.Context(), r.PathValue("id"))
		reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
	})
	mux.api("GET /projects/{key}/extensions", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.svc.Extensions().ForProject(r.Context(), r.PathValue("key"))
		reply(w, r, http.StatusOK, map[string]any{"extensions": v}, err)
	})
	mux.api("PUT /projects/{key}/extensions/{id}", a.apiProjectExtension)
}

func (a *app) apiExtensionInstall(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Package []byte `json:"package"`
		Preview bool   `json:"preview"`
	}
	if err := readJSONMax(r, &in, extensionBodyMax); err != nil {
		writeErr(w, r, err)
		return
	}
	v, err := a.svc.Extensions().Install(r.Context(), in.Package, in.Preview)
	reply(w, r, http.StatusOK, v, err)
}

// enabled turns it on or off everywhere, version goes to an installed one
func (a *app) apiExtensionChange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool  `json:"enabled"`
		Version string `json:"version"` // the seq of an installed version
	}
	err := readJSON(r, &in)
	ext, id := a.svc.Extensions(), r.PathValue("id")
	var needs service.NeedsSettingsDTO
	if err == nil {
		switch {
		case in.Version != "" && in.Enabled == nil:
			var seq int64
			if seq, err = strconv.ParseInt(in.Version, 10, 64); err != nil {
				err = i18n.NotFound("err.ext.no_version", id)
			} else {
				needs, err = ext.Use(r.Context(), id, seq)
			}
		case in.Enabled != nil && in.Version == "":
			err = ext.Switch(r.Context(), id, *in.Enabled)
		default:
			err = i18n.Invalid("err.ext.change")
		}
	}
	reply(w, r, http.StatusOK, struct {
		OK bool `json:"ok"`
		service.NeedsSettingsDTO
	}{true, needs}, err)
}

func (a *app) apiProjectExtension(w http.ResponseWriter, r *http.Request) {
	var in struct {
		// only what changes; in settings null goes back to the default
		On     *bool `json:"on"`
		Strict *bool `json:"strict"`
		Settings map[string]any `json:"settings"`
	}
	err := readJSON(r, &in)
	if err == nil {
		err = a.svc.Extensions().SetForProject(r.Context(), r.PathValue("key"), r.PathValue("id"), in.On, in.Strict, in.Settings)
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}
