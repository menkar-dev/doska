package workflow

import (
	"github.com/menkar-dev/doska/internal/i18n"
)

// NamesOfWorkflow — имена по ролям процесса w: у каждой роли первый статус в порядке процесса.
func NamesOfWorkflow(w *Workflow, lang string) i18n.Names {
	var roles StatusRoles
	if w != nil {
		roles = w.Roles()
	}
	byRole := func(role string) string {
		if st := w.Status(roles.First(role)); st != nil {
			return st.Label
		}
		return ""
	}
	byCat := func(cat string) string {
		if w != nil {
			if st := w.FirstOf(cat); st != nil {
				return st.Label
			}
		}
		return ""
	}
	got := map[string]string{"backlog": byCat("backlog"), "done": byCat("done"), "cancelled": byCat("cancelled")}
	if w != nil {
		got["queue"], got["active"], got["review"] = byRole(roleQueue), byRole(RoleProgress), byRole(RoleReview)
		got["owner"], got["device"] = byRole(RoleWaitsOwner), byRole(RoleWaitsDevice)
	}
	return i18n.NamesFromRoles(lang, got)
}
