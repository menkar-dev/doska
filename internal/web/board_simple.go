package web

import (
	"net/http"
	"slices"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// topBar replaces the header of the layout on the board of a simple project.
type topBar struct {
	Key    string
	Name   string
	People []string
	Agents bool
	Find   string
}

type simpleView struct {
	Admin    bool
	Empty    bool // no card at all: the first column opens its new card field
	Labels   int
	Archived int // cards the board hides as old
	Showing  bool
}

const barPeople = 5

func (a *app) simpleBoard(r *http.Request, c *common, f store.Filter, name string, cols []*column) *simpleView {
	ctx := r.Context()
	bar := &topBar{Key: f.Project, Name: name, Find: r.URL.Query().Get("q")}
	cards := 0
	for _, col := range cols {
		cards += len(col.Cards)
		for _, cd := range col.Cards {
			switch {
			case cd.Assignee == "":
			case c.People.IsAgent(cd.Assignee):
				bar.Agents = true
			case !slices.Contains(bar.People, cd.Assignee) && len(bar.People) < barPeople:
				bar.People = append(bar.People, cd.Assignee)
			}
		}
	}
	c.Bar = bar
	c.Scripts = []string{"/static/simple.js"}
	v := &simpleView{
		Admin:   service.PrincipalOf(ctx).Require(service.PermAdminister, f.Project) == nil,
		Empty:   cards == 0 && bar.Find == "",
		Labels:  len(c.Labels),
		Showing: f.IncludeArchived,
	}
	all := store.Filter{Project: f.Project, ArchivedProject: f.ArchivedProject}
	cur, err := a.svc.Tasks().List(ctx, all)
	if err == nil {
		all.IncludeArchived = true
		var every []*store.Task
		if every, err = a.svc.Tasks().List(ctx, all); err == nil {
			v.Archived = len(every) - len(cur)
		}
	}
	if err != nil {
		logFailure(r, http.StatusInternalServerError, err)
	}
	return v
}

type checks struct{ Done, Total int }

// Checks sums the lists shown in the project; nil when they are empty.
func (c card) Checks() *checks {
	var out checks
	for _, b := range c.Fields {
		out.Done += b.Progress.Done
		out.Total += b.Progress.Total
	}
	if out.Total == 0 {
		return nil
	}
	return &out
}
