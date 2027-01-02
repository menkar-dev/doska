package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

func RequireAdmin(admin bool) error {
	if !admin {
		return i18n.Forbidden("err.forbidden.admins_only")
	}
	return nil
}

func RequireWrite(sees, writes bool, project string) error {
	if !sees {
		return i18n.NotFound("err.nf.project", project)
	}
	if !writes {
		return i18n.Forbidden("err.forbidden.read_only", project)
	}
	return nil
}

func ForbiddenPerm(perm, project string) error {
	return i18n.Forbidden("err.forbidden.perm", perm, project)
}

func ForbiddenTaskPerm(perm string, id int64, project string) error {
	return i18n.Forbidden("err.forbidden.task_perm", perm, id, project)
}

// A nil principal (an unchecked request) passes.
func RequireWriterAdmin(ctx context.Context) error { return RequireAdmin(WriterOf(ctx).IsAdmin()) }
