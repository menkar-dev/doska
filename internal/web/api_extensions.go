package web

import (
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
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
	mux.api("GET /extensions/{id}/versions/{seq}", a.apiExtensionSource)
	mux.api("POST /extensions/{id}/versions", a.apiExtensionSave)
	mux.api("POST /extensions/check", a.apiExtensionCheck)
	mux.api("POST /extensions/test", a.apiExtensionTest)
	mux.api("POST /extensions/trial", a.apiExtensionTrial)
	mux.api("GET /extension-api", a.apiExtensionAPI)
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
		On       *bool          `json:"on"`
		Strict   *bool          `json:"strict"`
		Settings map[string]any `json:"settings"`
	}
	err := readJSON(r, &in)
	if err == nil {
		err = a.svc.Extensions().SetForProject(r.Context(), r.PathValue("key"), r.PathValue("id"), in.On, in.Strict, in.Settings)
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

func extensionSeq(r *http.Request) (int64, error) {
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil {
		return 0, i18n.NotFound("err.ext.no_version", r.PathValue("id"))
	}
	return seq, nil
}

func (a *app) apiExtensionSource(w http.ResponseWriter, r *http.Request) {
	var v *service.ExtensionSourceDTO
	seq, err := extensionSeq(r)
	if err == nil {
		v, err = a.svc.Extensions().Source(r.Context(), r.PathValue("id"), seq)
	}
	reply(w, r, http.StatusOK, v, err)
}

type extensionFiles struct {
	Files []service.ExtensionFileDTO `json:"files"`
	New   bool                       `json:"new"` // the first version of a new extension
}

func (a *app) apiExtensionSave(w http.ResponseWriter, r *http.Request) {
	var in extensionFiles
	var v *service.ExtensionVersionDTO
	err := readJSONMax(r, &in, extensionBodyMax)
	if err == nil {
		v, err = a.svc.Extensions().SaveVersion(r.Context(), r.PathValue("id"), in.Files, in.New)
	}
	reply(w, r, http.StatusCreated, v, err)
}

// onBench reads the files and holds a person to a pace; false: the answer is written.
func (a *app) onBench(w http.ResponseWriter, r *http.Request, in any) bool {
	if p := issue.PrincipalOf(r.Context()); p != nil && !a.bench.Acquire(strconv.FormatInt(p.UserID, 10)) {
		w.Header().Set("Retry-After", "1")
		writeKey(w, r, http.StatusTooManyRequests, "err.ext.editor_busy")
		return false
	}
	if err := readJSONMax(r, in, extensionBodyMax); err != nil {
		writeErr(w, r, err)
		return false
	}
	return true
}

func (a *app) apiExtensionCheck(w http.ResponseWriter, r *http.Request) {
	var in extensionFiles
	if !a.onBench(w, r, &in) {
		return
	}
	v, err := a.svc.Extensions().Check(r.Context(), in.Files)
	reply(w, r, http.StatusOK, map[string]any{"problems": v}, err)
}

func (a *app) apiExtensionTest(w http.ResponseWriter, r *http.Request) {
	var in extensionFiles
	if !a.onBench(w, r, &in) {
		return
	}
	v, err := a.svc.Extensions().Test(r.Context(), in.Files)
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiExtensionTrial(w http.ResponseWriter, r *http.Request) {
	var in service.ExtensionTrialIn
	if !a.onBench(w, r, &in) {
		return
	}
	v, err := a.svc.Extensions().Trial(r.Context(), in)
	reply(w, r, http.StatusOK, v, err)
}

func (a *app) apiExtensionAPI(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Extensions().EditorAPI(r.Context())
	reply(w, r, http.StatusOK, v, err)
}
