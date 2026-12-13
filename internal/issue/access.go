package issue

import "github.com/menkar-dev/doska/internal/i18n"

// Право доступа: принципал живёт в хранилище и отвечает фактами, отказ за них решается здесь.

// RequireAdmin — настройки, пользователи, спринты и релизы только администратору.
func RequireAdmin(admin bool) error {
	if !admin {
		return i18n.Forbidden("err.forbidden.admins_only")
	}
	return nil
}

// RequireWrite — запись в проект: 404 для невидимого, 403 для читателя.
func RequireWrite(sees, writes bool, project string) error {
	if !sees {
		return i18n.NotFound("err.nf.project", project)
	}
	if !writes {
		return i18n.Forbidden("err.forbidden.read_only", project)
	}
	return nil
}
