package web

import (
	"maps"
	"net/http"
	"net/url"
	"slices"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// cardWindow is a card of a simple project, drawn over its board.
type cardWindow struct {
	T        *store.TaskDetail
	Back     string             // the board the window covers
	Columns  []workflow.WStatus // where the card may go, its own column included
	People   []string
	Agents   []string
	Items    []checkRow
	AddTo    string // the list new items go to; empty — the project has none
	Done     int
	Total    int
	Comments []store.Entry
	Runs     *service.IssueRunsDTO
	Labels   []tagChoice
	Watching bool
	// 0 — attachments are off
	AttachMax int64
}

type checkRow struct {
	List, ID, Text string
	Done           bool
}

type tagChoice struct {
	*service.LabelDTO
	On bool
}

// the lists of a card read as one; "cf_dod" takes the new items when it is on
const simpleList = "cf_dod"

func (a *app) cardWindow(r *http.Request, c *common, d *store.TaskDetail) *cardWindow {
	ctx := r.Context()
	w := &cardWindow{T: d, AttachMax: a.attachMax()}
	back := url.Values{"project": {d.Project}}
	for _, k := range []string{"q", "archived", "archived_projects"} {
		if v := r.URL.Query().Get(k); v != "" {
			back.Set(k, v)
		}
	}
	w.Back = "/?" + back.Encode()
	if wf, err := a.svc.Workflows().ProjectModel(ctx, d.Project); err != nil {
		logFailure(r, http.StatusInternalServerError, err)
	} else {
		allowed := wf.AllowedFrom(d.Status)
		for _, s := range wf.Statuses {
			if s.Key == d.Status || slices.ContainsFunc(allowed, func(x workflow.WStatus) bool { return x.Key == s.Key }) {
				w.Columns = append(w.Columns, s)
			}
		}
	}
	for _, n := range c.Create.Assignees {
		if c.People.IsAgent(n) {
			w.Agents = append(w.Agents, n)
		} else {
			w.People = append(w.People, n)
		}
	}
	for _, list := range slices.Sorted(maps.Keys(d.Fields)) {
		b := d.Fields[list]
		if w.AddTo == "" || list == simpleList {
			w.AddTo = list
		}
		w.Done += b.Progress.Done
		w.Total += b.Progress.Total
		for _, it := range b.Items {
			w.Items = append(w.Items, checkRow{List: list, ID: it.ID, Text: it.Text, Done: it.Done})
		}
	}
	for _, e := range d.Log {
		if e.Kind == "comment" && e.DeletedAt == "" {
			w.Comments = append(w.Comments, e)
		}
	}
	for _, l := range c.Labels {
		w.Labels = append(w.Labels, tagChoice{LabelDTO: l, On: slices.Contains(d.Tags, l.Key)})
	}
	for _, x := range d.Watchers {
		w.Watching = w.Watching || x.Who == c.Owner
	}
	runs, err := a.svc.Runs().ForSeen(ctx, d.ID, d.Project)
	if err != nil {
		logFailure(r, http.StatusInternalServerError, err)
	}
	w.Runs = runs
	return w
}
