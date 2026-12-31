package issue

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

// RuleEvent is one thing a write does to an issue, as the rules see it. What is not in the issue itself is read when a
// rule asks for it, once for the write.
type RuleEvent struct {
	Name     string // luaapi.Event…
	Task     int64  // 0 while the issue is not there yet
	Who, By  string
	State    *State // the issue after the change
	From, To *workflow.WStatus
	Comment  string
	Sprint   string // that it enters or leaves
	Why      string // it leaves a sprint

	ctx   context.Context
	tx    RuleFacts
	reads *ruleReads
	event map[string]any
}

// RuleFamily is what the links of an issue say about it.
type RuleFamily struct {
	Parent       string // key; "" when there is none or it is in another project
	SubtasksOpen int
	BlockersOpen int
}

// RuleBoard is what a rule is told of the board.
type RuleBoard struct {
	Today string
	URL   string // of the board, without a slash at the end; "" when it is not set
}

// ruleReads keeps what was read for one issue in one write. Lists, once read, are not changed.
type ruleReads struct {
	custom   string
	tags     []string // nil: read them
	blockers []int64  // of a new issue, which has no links yet
	parent   *int64   // the parent after the change; nil: read it

	open     *int
	git      *RuleGit
	family   *RuleFamily
	familyOf string
	lists    map[string][]ChecklistItemState
}

type byKey struct{}

// WithBy says who makes the changes of ctx: a person or an agent.
func WithBy(ctx context.Context, by string) context.Context {
	return context.WithValue(ctx, byKey{}, by)
}

// ByOf takes a write that nobody signed in for as an agent's.
func ByOf(ctx context.Context) string {
	if by, _ := ctx.Value(byKey{}).(string); by != "" {
		return by
	}
	return luaapi.ByAgent
}

func (e *RuleEvent) Project() string { return e.State.Project }

func (e *RuleEvent) Labels() ([]string, error) {
	r := e.reads
	if r.tags == nil && e.Task != 0 {
		tags, err := e.tx.Tags(e.ctx, e.Task)
		if err != nil {
			return nil, err
		}
		r.tags = append([]string{}, tags...)
	}
	return r.tags, nil
}

func (e *RuleEvent) Checklist(field string) ([]ChecklistItemState, error) {
	r := e.reads
	if got, ok := r.lists[field]; ok {
		return got, nil
	}
	items, err := e.tx.ChecklistItems(e.ctx, r.fields(), field)
	if err != nil {
		return nil, err
	}
	if r.lists == nil {
		r.lists = map[string][]ChecklistItemState{}
	}
	r.lists[field] = items
	return items, nil
}

func (r *ruleReads) fields() string {
	if r.custom == "" {
		return "{}"
	}
	return r.custom
}

// Git facts are of one project: an issue on its way to another has none there.
func (e *RuleEvent) Git() (RuleGit, error) {
	r, project := e.reads, e.State.Project
	if e.Task == 0 {
		return RuleGit{Project: project}, nil
	}
	if r.git != nil && r.git.Project == project {
		return *r.git, nil
	}
	m, _ := e.ctx.Value(ruleGitKey{}).(map[int64]RuleGit)
	git, ok := m[e.Task]
	if !ok || git.Project != project {
		var err error
		if git, err = e.tx.RuleGit(e.ctx, e.Task, project); err != nil {
			return RuleGit{}, err
		}
		git.Project = project
	}
	r.git = &git
	return git, nil
}

func (e *RuleEvent) OpenBlockers() (int, error) {
	r := e.reads
	if r.open != nil {
		return *r.open, nil
	}
	open := 0
	if e.Task != 0 {
		f, err := e.Family()
		if err != nil {
			return 0, err
		}
		open = f.BlockersOpen
	}
	for _, b := range r.blockers {
		cur, err := e.tx.Current(e.ctx, b)
		if err != nil {
			return 0, err
		}
		if !workflow.IsClosed(cur.Category) {
			open++
		}
	}
	r.open = &open
	return open, nil
}

func (e *RuleEvent) Family() (RuleFamily, error) {
	r, project := e.reads, e.State.Project
	if r.family == nil || r.familyOf != project {
		f, err := e.tx.RuleFamily(e.ctx, e.Task, r.parent, project)
		if err != nil {
			return f, err
		}
		r.family, r.familyOf = &f, project
	}
	return *r.family, nil
}

func stringList(v []string) []any {
	out := make([]any, len(v))
	for i, s := range v {
		out[i] = s
	}
	return out
}

func statusFacts(s *workflow.WStatus) map[string]any {
	if s == nil {
		return map[string]any{"key": "", "label": "", "category": "backlog"}
	}
	return map[string]any{"key": s.Key, "label": s.Label, "category": s.Category}
}

// issueFacts are the fields that a read of the issue alone gives.
func issueFacts(s *State, st *workflow.WStatus, board RuleBoard) map[string]any {
	iss := map[string]any{
		"key": s.Key, "type": s.Type, "title": s.Title, "project": s.Project,
		"priority": PriorityLabel(s.Priority), "assignee": s.Assignee, "due": s.Due, "start_date": s.Start,
		"sprint": s.SprintName, "fix_version": s.FixVersion,
		"status": statusFacts(st), "closed": st != nil && workflow.IsClosed(st.Category), "url": "",
	}
	if board.URL != "" && s.Key != "" {
		iss["url"] = board.URL + "/browse/" + s.Key
	}
	if s.Points != nil {
		iss["estimate"] = *s.Points
	}
	if s.Hours != nil {
		iss["estimate_hours"] = *s.Hours
	}
	if s.Value != nil {
		iss["value"] = *s.Value
	}
	return iss
}

// Facts is all a function of a rule sees: one issue, the change and who makes it.
func (e *RuleEvent) Facts() (map[string]any, error) {
	if e.event != nil {
		return e.event, nil
	}
	board := e.tx.RuleBoard()
	iss := issueFacts(e.State, e.To, board)
	iss["description"] = e.State.Description
	fields := map[string]any{}
	if err := json.Unmarshal([]byte(e.reads.fields()), &fields); err != nil {
		fields = map[string]any{}
	}
	lists := map[string]any{}
	for field, name := range map[string]string{FieldDoR: "dor", FieldDoD: "dod"} {
		items, err := e.Checklist(field)
		if err != nil {
			return nil, err
		}
		out := make([]any, len(items))
		for i, it := range items {
			out[i] = map[string]any{"text": it.Text, "required": it.Required, "done": it.Done}
		}
		lists[name] = out
		delete(fields, field)
	}
	// an issue without values costs no read
	if len(fields) > 0 {
		defs, err := e.tx.CustomFields(e.ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range defs {
			if !d.In(e.State.Project) {
				delete(fields, d.Key)
			}
		}
	}
	iss["fields"], iss["checklists"] = fields, lists

	tags, err := e.Labels()
	if err != nil {
		return nil, err
	}
	open, err := e.OpenBlockers()
	if err != nil {
		return nil, err
	}
	git, err := e.Git()
	if err != nil {
		return nil, err
	}
	family, err := e.Family()
	if err != nil {
		return nil, err
	}
	pulls := make([]any, len(git.Pulls))
	for i, p := range git.Pulls {
		pulls[i] = map[string]any{"number": p.Number, "title": p.Title, "state": p.State, "tests": p.Tests,
			"branch": p.Branch}
	}
	iss["labels"], iss["blockers_open"] = stringList(tags), open
	iss["branches"], iss["pulls"] = stringList(git.Branches), pulls
	iss["parent"], iss["subtasks_open"] = family.Parent, family.SubtasksOpen
	e.event = map[string]any{
		"event": e.Name, "issue": iss, "from": statusFacts(e.From), "to": statusFacts(e.To), "who": e.Who, "by": e.By,
		"today": board.Today, "comment": e.Comment, "sprint": e.Sprint, "why": e.Why,
	}
	return e.event, nil
}

// Change is one change put to the rules outside a write of the board: by the test runner of extensions.
type Change struct {
	Event    string
	Task     int64 // 0 for a new issue
	Who, By  string
	State    *State
	From, To *workflow.WStatus
	Tags     []string
	Blockers []int64
	Comment  string
	Sprint   string
	Why      string
}

// Ask builds the event and asks as a write of the board does.
func Ask(ctx context.Context, tx RuleFacts, s RuleSession, c Change) ([]RuleAnswer, error) {
	return s.Ask(&RuleEvent{Name: c.Event, Task: c.Task, Who: c.Who, By: c.By, State: c.State, From: c.From, To: c.To,
		Comment: c.Comment, Sprint: c.Sprint, Why: c.Why, ctx: ctx, tx: tx,
		reads: &ruleReads{custom: c.State.Custom, tags: c.Tags, blockers: c.Blockers}})
}

// Handle is how a text names the issue.
func (e *RuleEvent) Handle() string {
	if e.State.Key != "" {
		return e.State.Key
	}
	if e.Task != 0 {
		return "#" + strconv.FormatInt(e.Task, 10)
	}
	return ""
}
