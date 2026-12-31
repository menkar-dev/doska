package web

import (
	"net/http"

	"github.com/menkar-dev/doska/internal/service"
)

type extensionList struct {
	List       []service.ExtensionDTO
	AllOff     bool
	CanInstall bool
	MaxFails   int
}

// Shown: a board started without extensions speaks of them only when it has some.
func (l extensionList) Shown() bool { return !l.AllOff || len(l.List) > 0 }

type projectExtensions struct {
	Project          string
	ReadOnly, AllOff bool
	MaxFails         int
	List             []service.ProjectExtensionDTO
}

func (a *app) pageExtension(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ext, err := a.svc.Extensions().Get(ctx, r.PathValue("id"))
	if err != nil {
		uiErr(w, r, err)
		return
	}
	servers, err := a.svc.Git().Servers(ctx)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	c := a.common(r, "settings", "title.settings")
	c.Scripts = []string{"/static/extensions.js"}
	a.render(w, r, a.pg(r).extension, struct {
		common
		Ext        *service.ExtensionDetailDTO
		Git        bool
		AllOff     bool
		CanInstall bool
	}{c, ext, len(servers) > 0, a.svc.Extensions().AllOff(), service.CanManageTokens(ctx)})
}
