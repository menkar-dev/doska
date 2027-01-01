package web

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// groupValue is the group or lane an issue falls in; Kind "none" is the one without a value.
type groupValue struct {
	Kind  string
	Key   string // of the folded state
	Name  string
	Color string
	Of    string // the project of a release, when the issues are of several
	Epic  *store.Task
	pos   int    // the place among the field's own values
	rank  string // of an epic
}

// before puts the group without a value last, then goes by place, rank, name and epic number.
func (x groupValue) before(y groupValue) bool {
	none := func(v groupValue) int {
		if v.Kind == "none" || v.Kind == "uncat" {
			return 1
		}
		return 0
	}
	var xid, yid int64
	if x.Epic != nil && y.Epic != nil {
		xid, yid = x.Epic.ID, y.Epic.ID
	}
	return cmp.Or(cmp.Compare(none(x), none(y)), cmp.Compare(x.pos, y.pos), cmp.Compare(x.rank, y.rank),
		cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(xid, yid)) < 0
}

var noValue = groupValue{Kind: "none", Key: "none"}

// grouping is one way to group, the same for the lanes of the board and the groups of lists.
type grouping struct {
	Mode               string
	Label              string // the name of an own field
	LabelKey           string // the message with the name of a system one in the list of fields
	Off                bool   // listed, but there is nothing to choose: one project is open
	noneList, noneLane string
	listOnly           bool
	read               func(*app, context.Context, []*store.Task) func(*store.Task) groupValue
}

type groupings []*grouping

var systemGroupings = groupings{
	{Mode: "epic", noneList: "grp.no_epic", noneLane: "brd.uncategorized_cards", read: byEpic},
	{Mode: "assignee", noneList: "brd.unassigned_lane", noneLane: "brd.unassigned_lane", read: byAssignee},
	{Mode: "status", listOnly: true, read: byStatus},
	{Mode: "priority", LabelKey: "badge.priority", read: byPriority},
	{Mode: "type", LabelKey: "f.type", read: byType},
	{Mode: "release", LabelKey: "f.release", noneList: "grp.no_release", noneLane: "grp.no_release", read: byRelease},
	{Mode: "project", LabelKey: "f.project"},
}

// groupings are the system ones followed by the custom fields of type select and user that are not archived.
func (a *app) groupings(ctx context.Context) groupings {
	fields, err := a.svc.Fields().Registry(ctx, false)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("grouping: custom fields: %v", err)
		}
		return systemGroupings
	}
	out := slices.Clip(systemGroupings)
	for _, f := range fields {
		if f.Key == "" || (f.FieldType != issue.TypeSelect && f.FieldType != issue.TypeUser) {
			continue
		}
		g := &grouping{Mode: f.Key, Label: f.Name, noneList: "grp.no_value", noneLane: "grp.no_value"}
		if f.FieldType == issue.TypeUser {
			g.read = byValue(f.Key, func(sig string) (groupValue, bool) {
				return groupValue{Kind: "user", Key: "u:" + sig, Name: sig}, true
			})
		} else {
			options := map[string]groupValue{}
			for i, o := range f.Options {
				options[o.ID] = groupValue{Kind: "option", Key: "o:" + o.ID, Name: o.Name, Color: o.Color, pos: i}
			}
			g.read = byValue(f.Key, func(id string) (groupValue, bool) {
				v, ok := options[id]
				return v, ok
			})
		}
		out = append(out, g)
	}
	return out
}

// offered drops the own fields that none of the chosen projects shows; with none chosen, all full projects count.
// Grouping by project needs several of them: it is off with one chosen and absent with only one to see.
func (a *app) offered(ctx context.Context, gs groupings, visible []*service.ProjectDTO, chosen ...string) groupings {
	var keys, full []string
	for _, p := range visible {
		if slices.ContainsFunc(chosen, func(c string) bool { return strings.EqualFold(c, p.Key) || strings.EqualFold(c, p.Name) }) {
			keys = append(keys, p.Key)
		}
		if p.Mode != "simple" {
			full = append(full, p.Key)
		}
	}
	gs = slices.Clone(gs)
	for i, g := range gs {
		if g.Mode == "project" {
			p := *g
			p.Off, p.read = len(keys) == 1, byProject(visible)
			gs[i] = &p
		}
	}
	if len(visible) < 2 {
		gs = slices.DeleteFunc(gs, func(g *grouping) bool { return g.Mode == "project" })
	}
	if len(keys) == 0 {
		keys = full
	}
	var fields []string
	for _, g := range gs.Own() {
		fields = append(fields, g.Mode)
	}
	if len(fields) == 0 || len(keys) == 0 {
		return gs
	}
	shown, err := a.svc.Fields().Offered(ctx, keys, fields)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("grouping: field screens: %v", err)
		}
		return gs
	}
	return slices.DeleteFunc(gs, func(g *grouping) bool { return g.Label != "" && !slices.Contains(shown, g.Mode) })
}

// Listed are the fields in the list of the switch: the system ones without a button, then the custom ones.
func (gs groupings) Listed() groupings {
	return slices.DeleteFunc(slices.Clone(gs), func(g *grouping) bool { return g.Label == "" && g.LabelKey == "" })
}

// Own are the custom fields the switch offers.
func (gs groupings) Own() groupings {
	return slices.DeleteFunc(slices.Clone(gs), func(g *grouping) bool { return g.Label == "" })
}

// get is nil for no grouping, and for a choice this screen cannot apply.
func (gs groupings) get(mode string, lanes bool) *grouping {
	for _, g := range gs {
		if g.Mode == mode && g.read != nil && !g.Off && !(lanes && g.listOnly) {
			return g
		}
	}
	return nil
}

func (g *grouping) mode() string {
	if g == nil {
		return "none"
	}
	return g.Mode
}

// The choice of this visit, else the one this browser made on the same screen.
func (gs groupings) choice(r *http.Request, screen string) *grouping {
	v := r.URL.Query().Get("group")
	if v == "" {
		if c, err := r.Cookie("tb_group_" + screen); err == nil {
			v = c.Value
		}
	}
	return gs.get(v, false)
}

func byEpic(a *app, ctx context.Context, tasks []*store.Task) func(*store.Task) groupValue {
	epics := a.epicsOf(ctx, tasks)
	return func(t *store.Task) groupValue {
		e := epics[t.Parent]
		if e == nil {
			return noValue
		}
		return groupValue{Kind: "epic", Key: "e" + strconv.FormatInt(e.ID, 10), Epic: e, Color: e.ProjectColor, rank: e.Rank}
	}
}

func byAssignee(*app, context.Context, []*store.Task) func(*store.Task) groupValue {
	return func(t *store.Task) groupValue {
		if t.Assignee == "" {
			return noValue
		}
		return groupValue{Kind: "assignee", Key: "a:" + t.Assignee, Name: t.Assignee}
	}
}

func byPriority(*app, context.Context, []*store.Task) func(*store.Task) groupValue {
	return func(t *store.Task) groupValue {
		p := strconv.Itoa(t.Priority)
		return groupValue{Kind: "priority", Key: "p:" + p, Name: "P" + p, pos: t.Priority}
	}
}

func byType(a *app, ctx context.Context, _ []*store.Task) func(*store.Task) groupValue {
	types, err := a.store.Types(ctx)
	if err != nil && !i18n.Abandoned(ctx, err) {
		log.Printf("grouping: types: %v", err)
	}
	pos := map[string]int{}
	for i, t := range types {
		pos[t.Key] = i
	}
	return func(t *store.Task) groupValue {
		return groupValue{Kind: "type", Key: "t:" + t.Type, Name: t.Type, pos: pos[t.Type]}
	}
}

// Releases go by their date, those without one after them.
func byRelease(a *app, ctx context.Context, tasks []*store.Task) func(*store.Task) groupValue {
	date, read := map[int64]string{}, map[string]bool{}
	for _, t := range tasks {
		if t.FixVersionID == nil || read[t.Project] {
			continue
		}
		read[t.Project] = true
		versions, err := a.svc.Versions().List(ctx, t.Project, true)
		if err != nil && !i18n.Abandoned(ctx, err) {
			log.Printf("grouping: releases: %v", err)
		}
		for _, v := range versions {
			date[v.ID] = v.ReleaseDate
		}
	}
	several := slices.ContainsFunc(tasks, func(t *store.Task) bool { return t.Project != tasks[0].Project })
	return func(t *store.Task) groupValue {
		if t.FixVersionID == nil {
			return noValue
		}
		v := groupValue{Kind: "release", Key: "v:" + strconv.FormatInt(*t.FixVersionID, 10), Name: t.FixVersion, rank: cmp.Or(date[*t.FixVersionID], "9999")}
		if several {
			v.Of = t.ProjectName
		}
		return v
	}
}

func byProject(projects []*service.ProjectDTO) func(*app, context.Context, []*store.Task) func(*store.Task) groupValue {
	pos := map[string]int{}
	for i, p := range projects {
		pos[p.Key] = i
	}
	return func(*app, context.Context, []*store.Task) func(*store.Task) groupValue {
		return func(t *store.Task) groupValue {
			if t.Project == "" {
				return noValue
			}
			return groupValue{Kind: "project", Key: "pr:" + t.Project, Name: cmp.Or(t.ProjectName, t.Project), Color: t.ProjectColor, pos: pos[t.Project]}
		}
	}
}

func byStatus(a *app, ctx context.Context, _ []*store.Task) func(*store.Task) groupValue {
	wfs, err := a.svc.Workflows().Views(ctx)
	if err != nil && !i18n.Abandoned(ctx, err) {
		log.Printf("группировка списка: процессы: %v", err)
	}
	pos := map[string]int{}
	for _, w := range wfs {
		for i, st := range w.Statuses {
			if p, ok := pos[st.Key]; !ok || i < p {
				pos[st.Key] = i
			}
		}
	}
	return func(t *store.Task) groupValue {
		p, ok := pos[t.Status]
		if !ok {
			p = math.MaxInt
		}
		return groupValue{Kind: "status", Key: "s:" + t.Status, Name: t.StatusLabel, Color: t.StatusColor, pos: p}
	}
}

func byValue(field string, of func(string) (groupValue, bool)) func(*app, context.Context, []*store.Task) func(*store.Task) groupValue {
	return func(*app, context.Context, []*store.Task) func(*store.Task) groupValue {
		return func(t *store.Task) groupValue {
			var s string
			if json.Unmarshal(t.Values[field], &s) == nil && s != "" {
				if v, ok := of(s); ok {
					return v
				}
			}
			return noValue
		}
	}
}
