package view

import (
	"context"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// shared by REST and MCP
func Meta(ctx context.Context, s *store.Store, svc *service.Service, archived bool, lang string) (map[string]any, error) {
	projects, err := svc.Projects().List(ctx, archived)
	if err != nil {
		return nil, err
	}
	labels, err := svc.Labels().List(ctx)
	if err != nil {
		return nil, err
	}
	wfs, err := svc.Workflows().List(ctx)
	if err != nil {
		return nil, err
	}
	types, err := s.Types(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"workflows":  wfs,
		"categories": workflow.CategoryViews(lang),
		"link_types": store.LinkTypes,
		"types":      types,
		"points":     store.PointScale,
		"priorities": []string{"P0", "P1", "P2", "P3"},
		"projects":   projects,
		"labels":     labels,
	}, nil
}
