package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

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

func VisibleProjects(ps []*Project, canSee func(key string) bool) []*Project {
	out := make([]*Project, 0, len(ps))
	for _, p := range ps {
		if canSee(p.Key) {
			out = append(out, p)
		}
	}
	return out
}

// A hidden project answers like a missing one.
func LoadVisibleProject(ctx context.Context, r ProjectRepo, key string, canSee func(string) bool) (*Project, error) {
	if !canSee(key) {
		return nil, i18n.NotFound("err.nf.project", key)
	}
	return LoadProject(ctx, r, key)
}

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

// By default the Backlog panel is on and groups are expanded.
func (r BoardRec) CfgOf() BoardCfg {
	return BoardCfg{ShowBacklog: r.ShowBacklog == nil || *r.ShowBacklog, CollapseGroups: r.CollapseGroups != nil && *r.CollapseGroups}
}

func BoardSettingsOf(ctx context.Context, r ProjectRepo, project string, canSee func(string) bool) (BoardCfg, error) {
	if err := RequireProject(ctx, r, project, canSee); err != nil {
		return BoardCfg{}, err
	}
	recs, err := r.BoardRecs(ctx)
	if err != nil {
		return BoardCfg{}, err
	}
	cfg := recs[project].CfgOf()
	cfg.Columns, err = r.BoardColumns(ctx, project)
	return cfg, err
}

func ChecklistsOf(ctx context.Context, r ProjectRepo, project string, canSee func(string) bool) (map[string]ChecklistView, error) {
	if err := RequireProject(ctx, r, project, canSee); err != nil {
		return nil, err
	}
	return r.ChecklistViews(ctx, project)
}

// For several projects: on if any visible one has it on.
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

// For several projects: collapsed only if all visible ones are.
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
