package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения проектов: отказ «нет такого», видимость, умолчания настроек доски.

// LoadProject — проект по ключу; нет такого — NotFound.
func LoadProject(ctx context.Context, r ProjectRepo, key string) (*Project, error) {
	p, found, err := r.Project(ctx, key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.project", key)
	}
	return p, nil
}

// VisibleProjects — проекты, которые читающий видит, в прежнем порядке.
func VisibleProjects(ps []*Project, canSee func(key string) bool) []*Project {
	out := make([]*Project, 0, len(ps))
	for _, p := range ps {
		if canSee(p.Key) {
			out = append(out, p)
		}
	}
	return out
}

// LoadVisibleProject — проект, который читающий видит; скрытый от него отвечает как отсутствующий.
func LoadVisibleProject(ctx context.Context, r ProjectRepo, key string, canSee func(string) bool) (*Project, error) {
	if !canSee(key) {
		return nil, i18n.NotFound("err.nf.project", key)
	}
	return LoadProject(ctx, r, key)
}

// RequireProject — проект есть; скрытый от читающего отвечает как отсутствующий.
func RequireProject(ctx context.Context, r ProjectRepo, key string, canSee func(string) bool) error {
	if key != "" && !canSee(key) {
		return i18n.NotFound("err.nf.project", key)
	}
	ok, err := r.ProjectExists(ctx, key)
	if err != nil {
		return err
	}
	if !ok {
		return i18n.NotFound("err.nf.project", key)
	}
	return nil
}

// CfgOf — настройка с умолчаниями: панель Backlog включена, группы развёрнуты.
func (r BoardRec) CfgOf() BoardCfg {
	return BoardCfg{ShowBacklog: r.ShowBacklog == nil || *r.ShowBacklog, CollapseGroups: r.CollapseGroups != nil && *r.CollapseGroups}
}

// BoardSettingsOf — настройка доски проекта; скрытый или несуществующий проект — NotFound.
func BoardSettingsOf(ctx context.Context, r ProjectRepo, project string, canSee func(string) bool) (BoardCfg, error) {
	if err := RequireProject(ctx, r, project, canSee); err != nil {
		return BoardCfg{}, err
	}
	recs, err := r.BoardRecs(ctx)
	if err != nil {
		return BoardCfg{}, err
	}
	return recs[project].CfgOf(), nil
}

// ChecklistsOf — настройка обоих списков проекта; скрытый или несуществующий проект — NotFound.
func ChecklistsOf(ctx context.Context, r ProjectRepo, project string, canSee func(string) bool) (map[string]ChecklistView, error) {
	if err := RequireProject(ctx, r, project, canSee); err != nil {
		return nil, err
	}
	return r.ChecklistViews(ctx, project)
}

// BacklogShown — показывать ли панель на доске: проект один — по его настройке, иначе если включена хотя бы у
// одного из видимых.
func BacklogShown(recs map[string]BoardRec, project string, visible []string) bool {
	on := func(key string) bool { return recs[key].CfgOf().ShowBacklog }
	if project != "" {
		return on(project)
	}
	for _, k := range visible {
		if on(k) {
			return true
		}
	}
	return len(visible) == 0
}

// GroupsCollapsed — свёрнуты ли группы списков по умолчанию: проект один — по его настройке, иначе только если
// свёрнуты у всех видимых.
func GroupsCollapsed(recs map[string]BoardRec, project string, visible []string) bool {
	on := func(key string) bool { return recs[key].CfgOf().CollapseGroups }
	if project != "" {
		return on(project)
	}
	for _, k := range visible {
		if !on(k) {
			return false
		}
	}
	return len(visible) > 0
}
