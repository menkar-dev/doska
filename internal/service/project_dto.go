package service

import "github.com/menkar-dev/doska/internal/issue"

// JSON-форма DTO — контракт API, её стерегут эталоны.

// ProjectDTO — проект наружу.
type ProjectDTO struct {
	Key        string `json:"key"`
	Prefix     string `json:"prefix"` // префикс ключей задач: TSK → TSK-12
	Name       string `json:"name"`
	Color      string `json:"color"`
	WorkflowID int64  `json:"workflow_id"`
	Workflow   string `json:"workflow"`
	Archived   bool   `json:"archived"`
	ArchivedAt string `json:"archived_at,omitempty"`
	Open       int    `json:"open_tasks"`
	Total      int    `json:"tasks"`
}

func projectDTO(p *issue.Project) *ProjectDTO {
	if p == nil {
		return nil
	}
	return &ProjectDTO{Key: p.Key, Prefix: p.Prefix, Name: p.Name, Color: p.Color, WorkflowID: p.WorkflowID,
		Workflow: p.Workflow, Archived: p.Archived, ArchivedAt: p.ArchivedAt, Open: p.Open, Total: p.Total}
}

func projectDTOs(ps []*issue.Project) []*ProjectDTO {
	out := make([]*ProjectDTO, len(ps))
	for i, p := range ps {
		out[i] = projectDTO(p)
	}
	return out
}

// ProjectInputDTO — вход создания и правки проекта; nil-поля не трогаются.
type ProjectInputDTO struct {
	Key        string  `json:"key"`
	Prefix     *string `json:"prefix"`
	Name       *string `json:"name"`
	Color      *string `json:"color"`
	WorkflowID int64   `json:"workflow_id"`
	Author     string  `json:"author"`
}

func (in ProjectInputDTO) model() issue.ProjectInput {
	return issue.ProjectInput{Key: in.Key, Prefix: in.Prefix, Name: in.Name, Color: in.Color, WorkflowID: in.WorkflowID, Author: in.Author}
}

// BoardCfgDTO — настройка доски проекта наружу.
type BoardCfgDTO struct {
	ShowBacklog    bool `json:"show_backlog"`
	CollapseGroups bool `json:"collapse_groups"`
}

func boardCfgDTO(c issue.BoardCfg) BoardCfgDTO {
	return BoardCfgDTO{ShowBacklog: c.ShowBacklog, CollapseGroups: c.CollapseGroups}
}

// ChecklistCfgDTO — настройка списка DoR/DoD в проекте: наружу и на вход.
type ChecklistCfgDTO struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"` // none | warn | block
}

// ChecklistViewDTO — настройка вместе с именем поля.
type ChecklistViewDTO struct {
	Name string `json:"name"`
	ChecklistCfgDTO
}

func checklistViewDTOs(m map[string]issue.ChecklistView) map[string]ChecklistViewDTO {
	if m == nil {
		return nil
	}
	out := make(map[string]ChecklistViewDTO, len(m))
	for k, v := range m {
		out[k] = ChecklistViewDTO{Name: v.Name, ChecklistCfgDTO: ChecklistCfgDTO{Enabled: v.Enabled, Mode: v.Mode}}
	}
	return out
}

func checklistCfgs(in map[string]ChecklistCfgDTO) map[string]issue.ChecklistCfg {
	out := make(map[string]issue.ChecklistCfg, len(in))
	for k, c := range in {
		out[k] = issue.ChecklistCfg{Enabled: c.Enabled, Mode: c.Mode}
	}
	return out
}
