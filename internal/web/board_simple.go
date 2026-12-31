package web

import (
	"net/http"
	"net/url"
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
	Keep   string // the query a card link carries, so that closing it returns to the same board
}

type simpleView struct {
	Admin    bool
	Edit     bool // columns may be changed: an archived project is read only
	Room     bool // one more column fits
	Empty    bool // no card at all: the first column opens its new card field
	Labels   int
	Archived int // cards the board hides as old
	Showing  bool
	Card     *cardWindow    // the card open over the board
	All      map[string]int // cards per column, hidden ones included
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
	kept := url.Values{}
	for k, v := range map[string]string{"q": bar.Find, "archived": r.URL.Query().Get("archived"), "archived_projects": r.URL.Query().Get("archived_projects")} {
		if v != "" {
			kept.Set(k, v)
		}
	}
	if len(kept) > 0 {
		bar.Keep = "?" + kept.Encode()
	}
	c.Bar = bar
	c.Scripts = []string{"/static/simple.js"}
	v := &simpleView{
		Admin:   service.PrincipalOf(ctx).Require(service.PermAdminister, f.Project) == nil,
		Room:    len(cols) < a.svc.Projects().MaxColumns,
		Empty:   cards == 0 && bar.Find == "",
		Labels:  len(c.Labels),
		Showing: f.IncludeArchived,
	}
	if p, err := a.svc.Projects().Get(ctx, f.Project); err == nil {
		v.Edit = v.Admin && !p.Archived
	}
	if v.Edit {
		v.All = map[string]int{}
		if _, err := a.svc.Tasks().List(ctx, store.Filter{Project: f.Project, IncludeArchived: true, CountByStatus: v.All}); err != nil {
			logFailure(r, http.StatusInternalServerError, err)
		}
	}
	counts, err := a.svc.Tasks().CardCounts(ctx, f.Project)
	if err != nil {
		logFailure(r, http.StatusInternalServerError, err)
	}
	for _, col := range cols {
		for i := range col.Cards {
			n := counts[col.Cards[i].ID]
			col.Cards[i].Comments, col.Cards[i].Files = n.Comments, n.Files
		}
	}
	var current, every int
	all := store.Filter{Project: f.Project, ArchivedProject: f.ArchivedProject, CountInto: &current}
	if _, err = a.svc.Tasks().List(ctx, all); err == nil {
		all.IncludeArchived, all.CountInto = true, &every
		if _, err = a.svc.Tasks().List(ctx, all); err == nil {
			v.Archived = every - current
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
