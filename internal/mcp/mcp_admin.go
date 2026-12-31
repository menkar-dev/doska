package mcp

import (
	"context"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Инструменты MCP для планирования, настроек проектов и меток, процессов и справочников:
// тонкие обёртки над теми же методами Store, что и REST. Права и проверки — в Store.
// Удаление версий/проектов/процессов/меток, слияние меток и бэкап агентам не отдаются.

// wstatusIn — WStatus для схемы входа: цвет необязателен (его подбирает сервер).
type wstatusIn struct {
	ID         int64  `json:"id,omitempty" jsonschema:"status number from get_workflow: with it a changed key renames the status (issues stay); without it the old key is removed and the new one added; create_workflow ignores it"`
	Key        string `json:"key"`
	Label      string `json:"label"`
	Color      string `json:"color,omitempty" jsonschema:"#rrggbb"`
	Category   string `json:"category" jsonschema:"{categories}"`
	WIP        *int   `json:"wip,omitempty" jsonschema:"work-in-progress limit"`
	WaitsOwner bool   `json:"waits_owner,omitempty" jsonschema:"only category waiting: the issue waits for a decision"`
	Queue      bool   `json:"queue,omitempty" jsonschema:"only category active: taken into a sprint, not started yet"`
}

func wstatuses(in []wstatusIn) []service.StatusDTO {
	out := make([]service.StatusDTO, len(in))
	for i, s := range in {
		out[i] = service.StatusDTO{ID: s.ID, Key: s.Key, Label: s.Label, Color: s.Color, Category: s.Category, WIP: s.WIP, WaitsOwner: s.WaitsOwner, Queue: s.Queue}
	}
	return out
}

func wtransitions(in []workflow.Transition) []service.TransitionDTO {
	if in == nil {
		return nil
	}
	out := make([]service.TransitionDTO, len(in))
	for i, t := range in {
		out[i] = service.TransitionDTO{From: t.From, To: t.To}
	}
	return out
}

type versionRefIn struct {
	Version string `json:"version" jsonschema:"version number or name (with project)"`
	Project string `json:"project,omitempty" jsonschema:"project key, if version is a name"`
}

type updateVersionIn struct {
	Author      string  `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Version     string  `json:"version" jsonschema:"version number or name (with project)"`
	Project     string  `json:"project,omitempty" jsonschema:"project key, if version is a name"`
	Name        *string `json:"name,omitempty" jsonschema:"new name (unique within the project, not digits only)"`
	Description *string `json:"description,omitempty"`
	StartDate   *string `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD; empty clears it"`
	ReleaseDate *string `json:"release_date,omitempty" jsonschema:"planned release date YYYY-MM-DD; empty clears it"`
}

type unreleaseIn struct {
	Author  string `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Version string `json:"version" jsonschema:"version number or name (with project)"`
	Project string `json:"project,omitempty" jsonschema:"project key, if version is a name"`
}

type worklogDeleteIn struct {
	Author string `json:"author" jsonschema:"your agent name (from claim_agent with the shared token) — the author of the entry"`
	ID     int64  `json:"id" jsonschema:"work log entry number (id in worklog from get_task)"`
}

type quickIn struct {
	Action      string  `json:"action" jsonschema:"list, save (create, or change by id) or delete"`
	Author      string  `json:"author,omitempty" jsonschema:"your agent name, for save and delete"`
	ID          int64   `json:"id,omitempty" jsonschema:"filter number, to change or delete"`
	Project     string  `json:"project,omitempty" jsonschema:"for list and a new filter; empty — workspace-wide"`
	Name        *string `json:"name,omitempty" jsonschema:"button text, up to 40 characters"`
	JQL         *string `json:"jql,omitempty" jsonschema:"query without ORDER BY"`
	Description *string `json:"description,omitempty" jsonschema:"tooltip"`
	Position    *int    `json:"position,omitempty" jsonschema:"place in the row, from 0"`
}

type filterDeleteIn struct {
	Author string `json:"author" jsonschema:"your agent name (from claim_agent with the shared token) — the author of the filter"`
	Filter string `json:"filter" jsonschema:"saved filter: name or number (list_filters)"`
}

type markReadIn struct {
	Author string  `json:"author" jsonschema:"your agent name (from claim_agent with the shared token): whose notifications"`
	IDs    []int64 `json:"ids,omitempty" jsonschema:"notification numbers (my_notifications) to mark as read"`
	All    bool    `json:"all,omitempty" jsonschema:"mark all of mine as read; instead of ids"`
}

type createProjectIn struct {
	Author     string `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Key        string `json:"key" jsonschema:"project key (latin, as in list_projects)"`
	Prefix     string `json:"prefix,omitempty" jsonschema:"prefix of issue keys; derived from the key by default"`
	Name       string `json:"name,omitempty"`
	Color      string `json:"color,omitempty" jsonschema:"#rrggbb"`
	WorkflowID int64  `json:"workflow_id,omitempty" jsonschema:"workflow number (list_workflows); the default one if omitted"`
	Owner      string `json:"owner,omitempty" jsonschema:"user or agent name that gets the administrator role of the project"`
	Mode       string `json:"mode,omitempty" jsonschema:"simple (own columns, free moves) or full (default)"`
}

type setProjectModeIn struct {
	Author  string `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Project string `json:"project" jsonschema:"project key"`
	Mode    string `json:"mode" jsonschema:"simple or full"`
	DryRun  *bool  `json:"dry_run,omitempty" jsonschema:"true (default) — only the plan; false — apply, allowed for agents only when no issue changes its status"`
}

type updateProjectIn struct {
	Author string  `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Key    string  `json:"key" jsonschema:"project key"`
	Prefix *string `json:"prefix,omitempty" jsonschema:"new prefix of issue keys; old keys keep resolving"`
	Name   *string `json:"name,omitempty"`
	Color  *string `json:"color,omitempty" jsonschema:"#rrggbb"`
}

type archiveProjectIn struct {
	Author  string `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Key     string `json:"key" jsonschema:"project key"`
	Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true: the project becomes read-only"`
}

type unarchiveProjectIn struct {
	Author string `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Key    string `json:"key" jsonschema:"project key"`
}

type checklistsIn struct {
	Author  string                   `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Project string                   `json:"project" jsonschema:"project key"`
	CfDor   *service.ChecklistCfgDTO `json:"cf_dor,omitempty" jsonschema:"Definition of Ready: {enabled, mode none|warn|block}"`
	CfDod   *service.ChecklistCfgDTO `json:"cf_dod,omitempty" jsonschema:"Definition of Done: {enabled, mode none|warn|block}"`
}

type projectKeyIn struct {
	Project string `json:"project" jsonschema:"project key"`
}

type boardSettingsIn struct {
	Author         string `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Project        string `json:"project" jsonschema:"project key"`
	ShowBacklog    *bool  `json:"show_backlog,omitempty" jsonschema:"show the backlog column on the project's board"`
	CollapseGroups *bool  `json:"collapse_groups,omitempty" jsonschema:"list groups (epics etc.) start collapsed"`
}

type createLabelIn struct {
	Author      string  `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Key         string  `json:"key" jsonschema:"label key (as in tags of issues)"`
	Name        *string `json:"name,omitempty"`
	Color       *string `json:"color,omitempty" jsonschema:"#rrggbb"`
	Description *string `json:"description,omitempty"`
}

type updateLabelIn struct {
	Author      string  `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Key         string  `json:"key" jsonschema:"label key"`
	Name        *string `json:"name,omitempty"`
	Color       *string `json:"color,omitempty" jsonschema:"#rrggbb"`
	Description *string `json:"description,omitempty"`
}

type auditIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"how many entries (50 by default)"`
}

type listWorkflowsIn struct {
	ID int64 `json:"id,omitempty" jsonschema:"one workflow with issue counts per status (counts, archived_counts); without it — all workflows"`
}

type createWorkflowIn struct {
	Author      string                `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Name        string                `json:"name"`
	Statuses    []wstatusIn           `json:"statuses,omitempty" jsonschema:"statuses in order: key, label, color, category (list_statuses shows the shape)"`
	Transitions []workflow.Transition `json:"transitions,omitempty" jsonschema:"allowed transitions {from, to}; empty — free"`
	CopyFrom    int64                 `json:"copy_from,omitempty" jsonschema:"copy statuses and transitions from this workflow"`
}

type saveWorkflowIn struct {
	Author      string                `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	ID          int64                 `json:"id" jsonschema:"workflow number (list_workflows)"`
	Name        string                `json:"name"`
	Statuses    []wstatusIn           `json:"statuses" jsonschema:"the whole list of statuses"`
	Transitions []workflow.Transition `json:"transitions,omitempty" jsonschema:"the whole list of transitions; empty — free"`
	Mapping     map[string]string     `json:"mapping,omitempty" jsonschema:"removed status -> where its issues go"`
	DryRun      *bool                 `json:"dry_run,omitempty" jsonschema:"true (default) — only the plan: how many issues go where; false — apply, allowed for agents only when no issue moves"`
}

type setProjectWorkflowIn struct {
	Author     string            `json:"author" jsonschema:"your agent name (from claim_agent with the shared token)"`
	Project    string            `json:"project" jsonschema:"project key"`
	WorkflowID int64             `json:"workflow_id" jsonschema:"the new workflow (list_workflows)"`
	Mapping    map[string]string `json:"mapping,omitempty" jsonschema:"status of the old workflow -> status of the new one"`
	DryRun     *bool             `json:"dry_run,omitempty" jsonschema:"true (default) — only the plan: how many issues go where; false — apply, allowed for agents only when no issue moves"`
}

type metaIn struct {
	IncludeArchived bool `json:"include_archived,omitempty" jsonschema:"archived projects too"`
}

type suggestIn struct {
	Q   string `json:"q,omitempty" jsonschema:"the text typed so far"`
	Pos *int   `json:"pos,omitempty" jsonschema:"cursor position in characters from 0; the end of q by default"`
}

type summaryIn struct {
	ArchivedProjects bool `json:"archived_projects,omitempty" jsonschema:"count issues of archived projects too"`
}

// planResult — план процесса; при отказе вместе с текстом ошибки: агенту нужно и что предлагалось.
func planResult(ctx context.Context, plan *service.WorkflowPlanDTO, err error) (*mcp.CallToolResult, any, error) {
	if err != nil && plan != nil {
		logInternal(ctx, "workflow", err)
		res, _, _ := textResult(map[string]any{"error": i18n.ErrText(i18n.LangOfCtx(ctx), err), "code": i18n.ErrKey(err), "plan": plan})
		res.IsError = true
		return res, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return textResult(plan)
}

// wantDry: без явного dry_run=false процесс только планируется.
func wantDry(v *bool) bool { return v == nil || *v }

func suggestPos(pos *int) (int, error) {
	if pos == nil {
		return -1, nil
	}
	if *pos < 0 {
		return 0, i18n.Invalid("err.api.pos", *pos)
	}
	return *pos, nil
}

func addAdminTools(s *mcp.Server, st *store.Store, svc *service.Service) {
	addTool(s, &mcp.Tool{
		Name:        "get_version",
		Annotations: readOnly,
		Description: "A release: dates, status, progress and all its issues (closed ones too, short form).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in versionRefIn) (*mcp.CallToolResult, any, error) {
		id, err := svc.Versions().ID(ctx, in.Project, in.Version)
		if err != nil {
			return nil, nil, err
		}
		v, err := svc.Versions().Get(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		ts, err := svc.Versions().Tasks(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		return textResult(map[string]any{"version": v, "tasks": compactAll(ts)})
	})

	addTool(s, &mcp.Tool{
		Name:        "update_version",
		Annotations: closedW,
		Description: "Edit a release: name, description, start_date, release_date (planned). The same rules as in the UI and REST; a released version or an archived project may refuse.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateVersionIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		id, err := svc.Versions().ID(ctx, in.Project, in.Version)
		if err != nil {
			return nil, nil, err
		}
		v, err := svc.Versions().Update(ctx, id, service.VersionInputDTO{Name: in.Name, Description: in.Description,
			StartDate: in.StartDate, ReleaseDate: in.ReleaseDate, Author: in.Author})
		if err != nil {
			return nil, nil, err
		}
		return textResult(v)
	})

	addTool(s, &mcp.Tool{
		Name:        "unrelease_version",
		Annotations: closedW,
		Description: "Take the release mark off a version. Only when the user asks.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in unreleaseIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		id, err := svc.Versions().ID(ctx, in.Project, in.Version)
		if err != nil {
			return nil, nil, err
		}
		v, err := svc.Versions().Unrelease(ctx, id, in.Author)
		if err != nil {
			return nil, nil, err
		}
		return textResult(v)
	})

	addTool(s, &mcp.Tool{
		Name:        "delete_worklog",
		Annotations: destructiveW,
		Description: "Delete your own work log entry (id from get_task, worklog): its time goes back to the remaining estimate. Other people's and the owner account's — rejected.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in worklogDeleteIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		if err := svc.Worklogs().Delete(ctx, in.ID, in.Author); err != nil {
			return nil, nil, err
		}
		return textResult(map[string]any{"deleted": in.ID})
	})

	addTool(s, &mcp.Tool{
		Name:        "delete_filter",
		Annotations: destructiveW,
		Description: "Delete your own saved filter (name or number). Someone else's and the owner account's — rejected.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in filterDeleteIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		f, err := svc.Filters().DeleteByRef(ctx, in.Filter, in.Author)
		if err != nil {
			return nil, nil, err
		}
		return textResult(map[string]any{"deleted": f.ID, "name": f.Name})
	})

	addTool(s, &mcp.Tool{
		Name:        "mark_notifications_read",
		Annotations: closedW,
		Description: "Mark my notifications as read: ids (numbers from my_notifications) or all=true. Only your own.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in markReadIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		n, err := svc.Notifications().MarkRead(ctx, in.Author, in.IDs, in.All)
		if err != nil {
			return nil, nil, err
		}
		unread, err := svc.Notifications().Unread(ctx, in.Author)
		if err != nil {
			return nil, nil, err
		}
		return textResult(map[string]any{"marked": n, "unread": unread})
	})

	addTool(s, &mcp.Tool{
		Name:        "create_project",
		Annotations: closedW,
		Description: "Create a project (administrators only). Its workflow is workflow_id or the default one. Projects are the user's decision: create them only when asked.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createProjectIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		pi := service.ProjectInputDTO{Key: in.Key, Name: &in.Name, WorkflowID: in.WorkflowID, Author: in.Author, Owner: in.Owner, Mode: in.Mode}
		if in.Prefix != "" {
			pi.Prefix = &in.Prefix
		}
		if in.Color != "" {
			pi.Color = &in.Color
		}
		p, err := svc.Projects().Create(ctx, pi)
		if err != nil {
			return nil, nil, err
		}
		return textResult(p)
	})

	addTool(s, &mcp.Tool{
		Name:        "update_project",
		Annotations: closedW,
		Description: "Edit a project: name, color, prefix of issue keys (administrators only; the prefix of an archived project is refused). The workflow is changed with set_project_workflow.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateProjectIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		p, err := svc.Projects().Update(ctx, in.Key, service.ProjectInputDTO{Prefix: in.Prefix, Name: in.Name, Color: in.Color, Author: in.Author})
		if err != nil {
			return nil, nil, err
		}
		return textResult(p)
	})

	addTool(s, &mcp.Tool{
		Name:        "archive_project",
		Annotations: closedW,
		Description: "Archive a project: its issues become read-only. Requires confirm=true. Only when the user asks.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in archiveProjectIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		p, err := svc.Projects().Archive(ctx, in.Key, in.Confirm, in.Author)
		if err != nil {
			return nil, nil, err
		}
		return textResult(p)
	})

	addTool(s, &mcp.Tool{
		Name:        "unarchive_project",
		Annotations: closedW,
		Description: "Bring an archived project back (administrators only).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in unarchiveProjectIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		p, err := svc.Projects().Unarchive(ctx, in.Key, in.Author)
		if err != nil {
			return nil, nil, err
		}
		return textResult(p)
	})

	addTool(s, &mcp.Tool{
		Name:        "set_project_checklists",
		Annotations: closedW,
		Description: "A project's DoR/DoD switches: cf_dor and cf_dod, each {enabled, mode none|warn|block}; the one not named stays as is (administrators only; an archived project is refused). An agent may only make a list stricter: a person switches it off or from block to warn. " +
			"The current values are in get_workflow (checklists); the items are written per issue: update_task checklist.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in checklistsIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		cfg := map[string]service.ChecklistCfgDTO{}
		if in.CfDor != nil {
			cfg["cf_dor"] = *in.CfDor
		}
		if in.CfDod != nil {
			cfg["cf_dod"] = *in.CfDod
		}
		v, err := svc.Projects().SetChecklists(ctx, in.Project, cfg, in.Author)
		if err != nil {
			return nil, nil, err
		}
		return textResult(v)
	})

	addTool(s, &mcp.Tool{
		Name:        "get_board_settings",
		Annotations: readOnly,
		Description: "A project's board settings: show_backlog (the backlog column on the board; on by default), collapse_groups (grouped lists start collapsed; off by default), columns (the chosen board columns, absent by default; set over REST).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in projectKeyIn) (*mcp.CallToolResult, any, error) {
		v, err := svc.Projects().BoardSettings(ctx, in.Project)
		if err != nil {
			return nil, nil, err
		}
		return textResult(v)
	})

	addTool(s, &mcp.Tool{
		Name:        "set_board_settings",
		Annotations: closedW,
		Description: "Show or hide the backlog column on a project's board and set whether list groups start collapsed; pass only the fields to change (administrators only; an archived project is refused).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in boardSettingsIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		v, err := svc.Projects().SetBoardSettings(ctx, in.Project, in.ShowBacklog, in.CollapseGroups, nil, in.Author)
		if err != nil {
			return nil, nil, err
		}
		return textResult(v)
	})

	addTool(s, &mcp.Tool{
		Name:        "quick_filters",
		Annotations: closedW,
		Description: "Quick filter buttons above the board: list, save or delete. Writing: project administrators; workspace-wide ones: administrators only.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in quickIn) (*mcp.CallToolResult, any, error) {
		if in.Action == "list" {
			v, err := svc.QuickFilters().List(ctx, in.Project)
			if err != nil {
				return nil, nil, err
			}
			return textResult(map[string]any{"items": v})
		}
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		dto := service.QuickInputDTO{Name: in.Name, JQL: in.JQL, Description: in.Description, Position: in.Position, Author: in.Author}
		var v any = map[string]bool{"ok": true}
		var err error
		switch {
		case in.Action == "delete":
			err = svc.QuickFilters().Delete(ctx, in.ID, in.Author)
		case in.Action != "save":
			err = i18n.Invalid("err.quick.action", in.Action)
		case in.ID == 0:
			v, err = svc.QuickFilters().Create(ctx, in.Project, dto)
		default:
			v, err = svc.QuickFilters().Update(ctx, in.ID, dto)
		}
		if err != nil {
			return nil, nil, err
		}
		return textResult(v)
	})

	addTool(s, &mcp.Tool{
		Name:        "create_label",
		Annotations: closedW,
		Description: "Create a label with a color and a description (create_labels=true in create_task makes one without them). Administrators only; create deliberately.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createLabelIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		l, err := svc.Labels().Create(ctx, service.LabelInputDTO{Key: in.Key, Name: in.Name, Color: in.Color, Description: in.Description, Author: in.Author})
		if err != nil {
			return nil, nil, err
		}
		return textResult(l)
	})

	addTool(s, &mcp.Tool{
		Name:        "update_label",
		Annotations: closedW,
		Description: "Edit a label: name, color, description (administrators only). The key does not change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateLabelIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		l, err := svc.Labels().Update(ctx, in.Key, service.LabelInputDTO{Name: in.Name, Color: in.Color, Description: in.Description, Author: in.Author})
		if err != nil {
			return nil, nil, err
		}
		return textResult(l)
	})

	addTool(s, &mcp.Tool{
		Name:        "get_audit",
		Annotations: readOnly,
		Description: "The settings log (projects, workflows, labels, releases, sprints), newest first. Administrators only.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in auditIn) (*mcp.CallToolResult, any, error) {
		es, err := svc.Audit().Recent(ctx, in.Limit)
		if err != nil {
			return nil, nil, err
		}
		return textResult(map[string]any{"audit": es})
	})

	addTool(s, &mcp.Tool{
		Name:        "list_workflows",
		Annotations: readOnly,
		Description: "Workflows: statuses with categories, transitions, projects on each. With id — one workflow, and for administrators the number of issues in each status (counts, archived_counts).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listWorkflowsIn) (*mcp.CallToolResult, any, error) {
		if in.ID != 0 {
			v, err := svc.Workflows().Get(ctx, in.ID)
			if err != nil {
				return nil, nil, err
			}
			return textResult(v)
		}
		out, err := svc.Workflows().Shared(ctx)
		if err != nil {
			return nil, nil, err
		}
		return textResult(map[string]any{"workflows": out})
	})

	addTool(s, &mcp.Tool{
		Name:        "create_workflow",
		Annotations: closedW,
		Description: "Create a workflow (administrators only): name and statuses/transitions, or copy_from another workflow. It moves no issues. Workflows are the user's decision: create them only when asked.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createWorkflowIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		wf, err := svc.Workflows().Create(ctx, service.WorkflowInputDTO{Name: in.Name, Statuses: wstatuses(in.Statuses), Transitions: wtransitions(in.Transitions),
			CopyFrom: in.CopyFrom, Author: in.Author})
		if err != nil {
			return nil, nil, err
		}
		return textResult(wf)
	})

	addTool(s, &mcp.Tool{
		Name:        "save_workflow",
		Annotations: closedW,
		Description: "Save a workflow whole: name, statuses, transitions (administrators only). Without dry_run=false it is only a plan (changes, moves: how many issues go from where to where), nothing is written. " +
			"A status with issues cannot be removed without mapping (the refusal names how many it holds). need_backlog=true in the plan: no status of category backlog is left — give that category to one of the remaining statuses, otherwise the workflow is not saved. To rename a status key pass the status with its id (get_workflow): it is renamed in place, issues stay; without id the old key is removed and the new one added. Applying is allowed here only when no issue moves; a change that moves issues is applied by an administrator in the UI after looking at the plan.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in saveWorkflowIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		wi := service.WorkflowInputDTO{Name: in.Name, Statuses: wstatuses(in.Statuses), Transitions: wtransitions(in.Transitions), Mapping: in.Mapping, Author: in.Author}
		return runPlan(ctx, wantDry(in.DryRun), func(dry, noMoves bool) (*service.WorkflowPlanDTO, error) {
			wi.DryRun, wi.NoMoves = dry, noMoves
			return svc.Workflows().Save(ctx, in.ID, wi)
		})
	})

	addTool(s, &mcp.Tool{
		Name:        "set_project_workflow",
		Annotations: closedW,
		Description: "Move a project to another workflow (administrators only). Without dry_run=false it is only a plan (moves: how many issues go from which status to which), nothing is written. " +
			"mapping — old status -> new one. Applying is allowed here only when no issue moves; a change that moves issues is applied by an administrator in the UI after looking at the plan.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in setProjectWorkflowIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		pi := service.ProjectWorkflowInputDTO{WorkflowID: in.WorkflowID, Mapping: in.Mapping, Author: in.Author}
		return runPlan(ctx, wantDry(in.DryRun), func(dry, noMoves bool) (*service.WorkflowPlanDTO, error) {
			pi.DryRun, pi.NoMoves = dry, noMoves
			return svc.Workflows().SetProject(ctx, in.Project, pi)
		})
	})

	addTool(s, &mcp.Tool{
		Name:        "set_project_mode",
		Annotations: closedW,
		Description: "Switch a project between simple (its own columns, free moves) and full mode (project administrators). Nothing is deleted. Without dry_run=false it is only a plan. " +
			"Applying is allowed here only when no issue changes its status.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in setProjectModeIn) (*mcp.CallToolResult, any, error) {
		if err := needAuthor(in.Author); err != nil {
			return nil, nil, err
		}
		p, err := svc.Projects().SetMode(ctx, in.Project, service.ModeInputDTO{Mode: in.Mode, DryRun: wantDry(in.DryRun), Author: in.Author, NoMoves: true})
		if err != nil {
			return nil, nil, err
		}
		return textResult(p)
	})

	addTool(s, &mcp.Tool{
		Name:        "get_meta",
		Annotations: readOnly,
		Description: "Reference data as in the UI: workflows, status categories, link types, issue types, the SP scale, priorities, projects and labels.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in metaIn) (*mcp.CallToolResult, any, error) {
		m, err := view.Meta(ctx, st, svc, in.IncludeArchived, i18n.LangOfCtx(ctx))
		if err != nil {
			return nil, nil, err
		}
		return textResult(m)
	})

	addTool(s, &mcp.Tool{
		Name:        "get_fields",
		Annotations: readOnly,
		Description: "The fields of the query language and commands: JQL name and aliases, type, values, sorting, the command word; custom fields with type and options.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noIn) (*mcp.CallToolResult, any, error) {
		fs, err := svc.Fields().Registry(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		return textResult(map[string]any{"fields": fs, "preliminary": true})
	})

	addTool(s, &mcp.Tool{
		Name:        "jql_suggest",
		Annotations: readOnly,
		Description: "What can follow at the cursor in a JQL query (fields, operators, values with issue counts) and where the query does not parse.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in suggestIn) (*mcp.CallToolResult, any, error) {
		pos, err := suggestPos(in.Pos)
		if err != nil {
			return nil, nil, err
		}
		res, err := svc.Suggest().JQLSuggest(ctx, in.Q, pos)
		res.Localize(i18n.LangOfCtx(ctx))
		if err != nil {
			return nil, nil, err
		}
		return textResult(res)
	})

	addTool(s, &mcp.Tool{
		Name:        "command_suggest",
		Annotations: readOnly,
		Description: "What can follow at the cursor in an apply_command command (words, values) and where it does not parse.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in suggestIn) (*mcp.CallToolResult, any, error) {
		pos, err := suggestPos(in.Pos)
		if err != nil {
			return nil, nil, err
		}
		res, err := svc.Suggest().CommandSuggest(ctx, in.Q, pos)
		res.Localize(i18n.LangOfCtx(ctx))
		if err != nil {
			return nil, nil, err
		}
		return textResult(res)
	})

	addTool(s, &mcp.Tool{
		Name:        "get_summary",
		Annotations: readOnly,
		Description: "Backlog header totals as in GET /api/summary: SP by status and by project, remaining SP, open and unestimated issues. get_status is a different screen (/api/status).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in summaryIn) (*mcp.CallToolResult, any, error) {
		sum, err := svc.Tasks().Summary(ctx, in.ArchivedProjects)
		if err != nil {
			return nil, nil, err
		}
		return textResult(service.NewSummaryDTO(sum))
	})
}

// runPlan: сначала всегда пробный прогон; применять агенту можно, только если карточки
// никуда не переезжают — перенос применяет администратор по плану. Повторно это проверяет Store
// внутри транзакции (NoMoves): между планом и записью карточки могли переехать.
func runPlan(ctx context.Context, dry bool, run func(dry, noMoves bool) (*service.WorkflowPlanDTO, error)) (*mcp.CallToolResult, any, error) {
	plan, err := run(true, false)
	if err != nil || dry {
		return planResult(ctx, plan, err)
	}
	if err := plan.NoMovesCheck(); err != nil {
		return planResult(ctx, plan, err)
	}
	p, err := run(false, true)
	return planResult(ctx, p, err)
}
