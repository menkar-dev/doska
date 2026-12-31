package web

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/menkar-dev/doska/internal/service"
)

var screenLabels = map[string]string{
	"title": "fld.h.Summary", "description": "fld.h.Description", "project": "fld.project", "type": "fld.type", "status": "fld.state",
	"priority": "fld.priority", "assignee": "fld.assignee", "reporter": "fld.reporter", "sprint": "fld.sprint",
	"fix_version": "fld.fix_version", "parent": "fld.parent", "estimate": "fld.estimation", "estimate_hours": "fld.orig",
	"remaining_hours": "fld.remaining", "spent": "fld.spent", "start_date": "fld.start", "due": "fld.due", "value": "fld.value",
	"tags": "fld.labels", "refs": "fld.h.References", "watchers": "fld.watchers",
}

type screenRowView struct {
	service.ScreenFieldDTO
	LabelKey string // of a system field
}

type projectFields struct {
	Rows []screenRowView
	Data string // the answer of the REST read, for the script to start from
}

func (a *app) projectFields(ctx context.Context, project string) (*projectFields, error) {
	screen, err := a.svc.Fields().Screen(ctx, project, "")
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(screen)
	if err != nil {
		return nil, err
	}
	out := &projectFields{Data: string(data)}
	for _, f := range screen.Fields {
		out.Rows = append(out.Rows, screenRowView{f, screenLabels[f.Key]})
	}
	return out, nil
}

// fieldNames is how many projects a row of the list of fields names.
const fieldNames = 3

type fieldLine struct {
	service.FieldRowDTO
	Names []string // of the first projects of a field that is not in all of them
	More  int
	// for the window of the field: its projects, absent for all, and the issues holding a value by project
	Data, Used string
}

func (a *app) fieldLines(ctx context.Context) ([]fieldLine, []*service.ProjectDTO, error) {
	fields, err := a.svc.Fields().Custom(ctx)
	if err != nil {
		return nil, nil, err
	}
	projects, err := a.svc.Projects().List(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	out := make([]fieldLine, len(fields))
	for i, f := range fields {
		l := fieldLine{FieldRowDTO: f}
		if f.Projects != nil {
			keys, err := json.Marshal(*f.Projects)
			if err != nil {
				return nil, nil, err
			}
			l.Data = string(keys)
			for _, p := range projects {
				if slices.Contains(*f.Projects, p.Key) {
					l.Names = append(l.Names, p.Name)
				}
			}
			if len(l.Names) > fieldNames {
				l.Names, l.More = l.Names[:fieldNames], len(l.Names)-fieldNames
			}
		}
		used, err := json.Marshal(f.UsageBy)
		if err != nil {
			return nil, nil, err
		}
		l.Used = string(used)
		out[i] = l
	}
	return out, projects, nil
}
