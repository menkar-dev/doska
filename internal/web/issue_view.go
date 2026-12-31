package web

import (
	"context"
	"hash/fnv"
	"html/template"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

type issuePage struct {
	common
	T            *store.TaskDetail
	Workflow     string
	Assignees    []string              // owner и известные имена
	TaskVersions []*service.VersionDTO // невыпущенные и текущая задачи
	TaskSprints  []*service.SprintDTO  // идущий, затем запланированные по дате начала
	Parents      []*store.Task
	TypeChoices  issue.Types
	Reporter     string
	ReporterAt   string
	LastAuthor   string
	AttachMax    int64 // 0 — вложения выключены
	Activity     store.ActivityView
	Workflows    []service.WorkflowView
	Runs         *service.IssueRunsDTO
	Code         codeBlock
	Rows         []fieldRow
	ShowDesc     bool
	ShowRefs     bool
}

// the "Code" block: what repositories reported, or how to get them to
type codeBlock struct {
	Show, Connected bool
	Project, Handle string
	Repos           []service.TaskGitDTO
}

func (a *app) codeBlock(ctx context.Context, d *store.TaskDetail) codeBlock {
	b := codeBlock{Project: d.Project, Handle: d.Handle(), Repos: service.TaskGitDTOs(d.Git)}
	b.Show = len(b.Repos) > 0
	if b.Show || d.Key == "" || d.ProjectArchived {
		return b
	}
	b.Connected, _ = a.svc.Git().Connected(ctx, d.Project)
	b.Show = b.Connected || a.svc.Git().Require(ctx, d.Project) == nil
	return b
}

// прошла спринт кроме нынешнего
func (p *issuePage) SprintPast() bool {
	for _, s := range p.T.Sprints {
		if p.T.SprintID == nil || s.ID != *p.T.SprintID {
			return true
		}
	}
	return false
}

// SprintMoves is how often the issue was carried over; 0 leaves the sprints as a plain list.
func (p *issuePage) SprintMoves() int {
	n := 0
	for _, s := range p.T.Sprints {
		if s.Outcome == "carried_over" {
			n++
		}
	}
	if len(p.T.Sprints) < 2 {
		return 0
	}
	return n
}

func (a *app) issueData(ctx context.Context, c common, d *store.TaskDetail) *issuePage {
	p := &issuePage{common: c, T: d, AttachMax: a.attachMax(), Activity: store.BuildActivity(d.Log, d.Worklog)}
	if wf, err := a.svc.Workflows().Model(ctx, d.WorkflowID); err == nil {
		p.Workflow = wf.Name
	}
	if len(d.Log) > 0 {
		first, last := d.Log[0], d.Log[len(d.Log)-1]
		p.Reporter, p.ReporterAt, p.LastAuthor = first.Author, first.At, last.Author
	}
	p.Assignees = c.Create.Assignees
	p.Rows, p.ShowDesc, p.ShowRefs = a.issueFields(ctx, d)
	p.Runs, _ = a.svc.Runs().ForSeen(ctx, d.ID, d.Project)
	p.Workflows = a.svc.Workflows().AdminViews(ctx)
	if d.Project == "" {
		return p
	}
	if all, err := a.svc.Versions().List(ctx, d.Project, true); err == nil {
		for _, v := range all {
			if v.Status == "unreleased" || (d.FixVersionID != nil && v.ID == *d.FixVersionID) {
				p.TaskVersions = append(p.TaskVersions, v)
			}
		}
	}
	// в закрытый спринт задачу не кладут
	p.TaskSprints, _ = a.svc.Sprints().List(ctx, false)
	p.Parents = a.parentCandidates(ctx, p.Types, d)
	p.TypeChoices = p.typeChoices(d)
	p.Code = a.codeBlock(ctx, d)
	return p
}

// the top level has no parent; a subtask goes under a standard issue, the rest under the top level
func (a *app) parentCandidates(ctx context.Context, types issue.Types, d *store.TaskDetail) []*store.Task {
	level := types.Level(d.Type)
	if level == issue.LevelTop {
		return nil
	}
	want := types.OfLevel(issue.LevelTop)
	if level == issue.LevelSub {
		want = types.OfLevel(issue.LevelStandard)
	}
	if len(want) == 0 {
		return nil
	}
	list, err := a.svc.Tasks().List(ctx, store.Filter{Project: d.Project, Type: want,
		Category: []string{"backlog", "active", "waiting"}, Sort: "rank", Limit: 200, ArchivedProject: true})
	if err != nil {
		return nil
	}
	out := list[:0]
	for _, t := range list {
		if t.ID != d.ID {
			out = append(out, t)
		}
	}
	return out
}

// the types the issue may be changed to: the set of its project and the one it has
func (p *issuePage) typeChoices(d *store.TaskDetail) issue.Types {
	set := p.TypeSets[d.Project]
	out := issue.Types{}
	for _, t := range p.Types {
		if t.Key == d.Type || set.Offers(t) {
			out = append(out, t)
		}
	}
	return out
}

func catEn(c string) string { return workflow.CategoryLabel(c) }

func fileKind(name, mime string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 && i < len(name)-1 && len(name)-i <= 6 {
		return strings.ToLower(name[i+1:])
	}
	if i := strings.IndexByte(mime, '/'); i >= 0 {
		return mime[i+1:]
	}
	return "file"
}

// «claude-design» → «CD», «owner» → «OW»
func initials(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || r == '.' || unicode.IsSpace(r) })
	var b []rune
	switch {
	case len(parts) >= 2:
		r1, _ := utf8.DecodeRuneInString(parts[0])
		r2, _ := utf8.DecodeRuneInString(parts[1])
		b = []rune{r1, r2}
	case len(parts) == 1:
		for _, r := range parts[0] {
			if len(b) == 2 {
				break
			}
			b = append(b, r)
		}
	default:
		return "?"
	}
	return strings.ToUpper(string(b))
}

// owner всегда синий, агенты — по хэшу имени
var avaColors = []string{"#8146d8", "#b54708", "#0c8599", "#2b8a3e", "#c2255c", "#5f3dc4", "#e8590c", "#1971c2"}

func avaColor(name string) string {
	if name == store.Owner() {
		return "#3b5bdb"
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	return avaColors[h.Sum32()%uint32(len(avaColors))]
}

// агента отличает форма, а не только цвет
func avatar(lang string, people service.People, name string, large bool) template.HTML {
	if name == "" {
		return ""
	}
	cls := "yt-ava"
	if large {
		cls += " lg"
	}
	title := people.Title(name)
	if people.IsAgent(name) {
		cls += " agent"
		title += i18n.Tr(lang, "pl.agent")
	}
	return template.HTML(`<span class="` + cls + `" style="--a:` + avaColor(name) + `" title="` +
		template.HTMLEscapeString(title) + `" aria-hidden="true">` + template.HTMLEscapeString(initials(people.Name(name))) + `</span>`)
}

func init() {
	for k, v := range (template.FuncMap{
		"catEn":      catEn,
		"priorityEn": view.PriorityEn,
		"fileKind":   fileKind,
		"emptyVal":   store.EmptyVal,
	}) {
		funcs[k] = v
	}
}

func (p *issuePage) LinkCount() int {
	r := p.T.Relations
	n := len(r.Blocks) + len(r.BlockedBy) + len(r.RelatesTo) + len(r.Duplicates) + len(r.DuplicatedBy)
	if r.Parent != nil {
		n++
	}
	return n
}
