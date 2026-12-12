package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// NamesOfProject — имена процесса проекта ("" или неизвестный — процесс по умолчанию).
func (s *Store) NamesOfProject(ctx context.Context, project, lang string) i18n.Names {
	w, err := s.WorkflowOf(ctx, project)
	if err != nil && project != "" {
		w, err = s.WorkflowOf(ctx, "")
	}
	if err != nil {
		return i18n.FallbackNames(lang)
	}
	return workflow.NamesOfWorkflow(w, lang)
}
