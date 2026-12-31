package web

import (
	"context"
	"encoding/json"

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
