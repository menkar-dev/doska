package web

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

type extensionList struct {
	List       []service.ExtensionDTO
	AllOff     bool
	CanInstall bool
	MaxFails   int
}

type projectExtensions struct {
	Project          string
	ReadOnly, AllOff bool
	Asleep           bool // the project is in the simple mode
	MaxFails         int
	List             []service.ProjectExtensionDTO
}

// editorScript is CodeMirror as built by editor/build.sh; only the page with the code asks for it.
var editorScript = func() string {
	b, err := webFS.ReadFile("web/static/vendor/codemirror.js")
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return "/static/vendor/codemirror.js?v=" + hex.EncodeToString(sum[:6])
}()

type extensionPage struct {
	common
	Ext        *service.ExtensionDetailDTO
	Code       *service.ExtensionSourceDTO
	Git        bool
	AllOff     bool
	CanInstall bool
	New        bool
	Editor     string
}

func (a *app) pageExtension(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	ext, err := a.svc.Extensions().Get(ctx, id)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	// who edits goes on from what was saved last, who reads wants what works
	var seq int64
	for _, v := range ext.Versions {
		if v.Current || seq == 0 {
			seq = v.Seq
		}
	}
	if service.CanManageTokens(ctx) {
		for _, v := range ext.Versions {
			seq = max(seq, v.Seq)
		}
	}
	if v := r.URL.Query().Get("version"); v != "" {
		if seq, err = strconv.ParseInt(v, 10, 64); err != nil {
			uiErr(w, r, i18n.NotFound("err.ext.no_version", id))
			return
		}
	}
	code, err := a.svc.Extensions().Source(ctx, id, seq)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	a.renderExtension(w, r, extensionPage{Ext: ext, Code: code})
}

// pageNewRule keeps nothing: the rule is there from its first saved version.
func (a *app) pageNewRule(w http.ResponseWriter, r *http.Request) {
	id, name := cmp.Or(r.URL.Query().Get("id"), "my-rule"), r.URL.Query().Get("name")
	files, err := a.svc.Extensions().Template(r.Context(), id, name)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	a.renderExtension(w, r, extensionPage{New: true, Code: &service.ExtensionSourceDTO{Files: files},
		Ext: &service.ExtensionDetailDTO{ExtensionDTO: service.ExtensionDTO{ID: id, Name: cmp.Or(name, id), State: "draft"}, Files: files}})
}

func (a *app) renderExtension(w http.ResponseWriter, r *http.Request, p extensionPage) {
	p.CanInstall = service.CanManageTokens(r.Context())
	if p.CanInstall {
		servers, err := a.svc.Git().Servers(r.Context())
		if err != nil {
			uiErr(w, r, err)
			return
		}
		p.Git = len(servers) > 0
	}
	p.common = a.common(r, "settings", "title.settings")
	p.Scripts = []string{"/static/extensions.js", "/static/luacomplete.js", "/static/luaeditor.js", "/static/luatrial.js"}
	p.Editor, p.AllOff = editorScript, a.svc.Extensions().AllOff()
	a.render(w, r, a.pg(r).extension, p)
}
