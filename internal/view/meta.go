package view

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// WorkflowView — процесс с картой «откуда куда можно» для клиентов.
type WorkflowView struct {
	*workflow.Workflow
	Allowed    map[string][]string `json:"allowed"`
	Free       bool                `json:"free"`
	Categories []map[string]string `json:"categories"`
	// Counts — карточек в каждом статусе (по всем проектам процесса); только у одного процесса.
	Counts map[string]int `json:"counts,omitempty"`
	// ArchivedCounts — то же в архивных проектах: их карточки миграция не трогает.
	ArchivedCounts map[string]int `json:"archived_counts,omitempty"`
}

func ViewWorkflow(w *workflow.Workflow) WorkflowView {
	return WorkflowView{Workflow: w, Allowed: w.AllowedMap(), Free: w.Free(), Categories: workflow.CategoryViews(i18n.DefaultLng)}
}

// Meta — словари для клиентов; общий для REST и MCP.
func Meta(ctx context.Context, s *store.Store, archived bool, lang string) (map[string]any, error) {
	projects, err := s.Projects(ctx, archived)
	if err != nil {
		return nil, err
	}
	labels, err := s.Labels(ctx)
	if err != nil {
		return nil, err
	}
	wfs, err := s.Workflows(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"workflows":  wfs,
		"categories": workflow.CategoryViews(lang),
		"link_types": store.LinkTypes,
		"types":      store.TaskTypes,
		"points":     store.PointScale,
		"priorities": []string{"P0", "P1", "P2", "P3"},
		"projects":   projects,
		"labels":     labels,
	}, nil
}

const Version = "0.1.0"
