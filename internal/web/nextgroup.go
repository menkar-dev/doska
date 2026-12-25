package web

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// nextGroup — открытые задачи с отметкой «следующий спринт»: на страницах бэклога они отдельной группой.
type nextGroup struct {
	Tasks  []*store.Task
	Points int
	// Planned — запланированный спринт уже есть: оставшихся в группе не пустили его правила.
	Planned bool
}

// splitNext собирает группу по фильтру страницы f и убирает её задачи из основного списка. Начатые с отметкой
// (хвост завершённого спринта) тоже в группе, хотя в самом бэклоге их нет.
func (a *app) splitNext(ctx context.Context, f store.Filter, list []*store.Task) ([]*store.Task, nextGroup, error) {
	f.Backlog, f.NextMarked, f.Sprint, f.Sort, f.Limit = false, true, "", "rank", 0
	f.Category = []string{"backlog", "active", "waiting"}
	var g nextGroup
	var err error
	if g.Tasks, err = a.svc.Tasks().List(ctx, f); err != nil {
		return nil, g, err
	}
	for _, t := range g.Tasks {
		if t.Points != nil {
			g.Points += *t.Points
		}
	}
	if len(g.Tasks) > 0 {
		sprints, err := a.svc.Sprints().List(ctx, false)
		if err != nil {
			return nil, g, err
		}
		g.Planned = slices.ContainsFunc(sprints, func(s *service.SprintDTO) bool { return s.State == "planned" && !s.Demo })
	}
	return slices.DeleteFunc(list, func(t *store.Task) bool { return t.NextSprint }), g, nil
}
