package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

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

// ForbiddenPerm — в видимом проекте нет права perm: отказ называет его.
func ForbiddenPerm(perm, project string) error {
	return i18n.Forbidden("err.forbidden.perm", perm, project)
}

// ForbiddenTaskPerm — то же для задачи: пакет называет отказавшую.
func ForbiddenTaskPerm(perm string, id int64, project string) error {
	return i18n.Forbidden("err.forbidden.task_perm", perm, id, project)
}

// RequireWriterAdmin — глобальная настройка (справочники, процессы, поля, пользователи): администратор
// или запрос без проверок.
func RequireWriterAdmin(ctx context.Context) error { return RequireAdmin(WriterOf(ctx).IsAdmin()) }
