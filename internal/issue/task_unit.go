package issue

import (
	"context"
	"reflect"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Writes only tasks, task_tags and task_keys. Other domains' records are named after their domains.
type TaskTx interface {
	// newest first
	RecentEvents(ctx context.Context, task int64, limit int) ([]LoggedEvent, error)
	RefReads
	Current(ctx context.Context, id int64) (*State, error)
	Snapshot(ctx context.Context, id int64) (*Task, error)
	Preview(ctx context.Context, ids []int64) ([]*Task, error)
	Tags(ctx context.Context, id int64) ([]string, error)
	// 0 means none.
	ParentOf(ctx context.Context, id int64) (int64, error)
	// empty if there are no entries
	LastAuthor(ctx context.Context, id int64) string
	TaskLabel(ctx context.Context, id int64) string
	ParentType(ctx context.Context, parent int64) (string, error)
	TypeReads
	// found is false if there is no issue.
	SprintOf(ctx context.Context, id int64) (sprint *int64, found bool, err error)
	AssigneeID(ctx context.Context, id int64) (int64, error)
	AuthorID(ctx context.Context, id int64) (int64, error)
	Linkable(ctx context.Context, id int64) (bool, error)
	LinkAssignee(ctx context.Context, id int64) error
	// empty if there is no neighbour
	NextRank(ctx context.Context) (string, error)
	NeighborRank(ctx context.Context, rank string, except int64, below bool) (string, error)

	Insert(ctx context.Context, r Row) (int64, error)
	Save(ctx context.Context, id int64, s State) error
	ValueReads
	// The edit changed no fields.
	Touch(ctx context.Context, id int64) error
	// SetRank moves updated_at.
	SetRank(ctx context.Context, id int64, rank string) error
	Rebalance(ctx context.Context) error
	AddTags(ctx context.Context, id int64, tags []string) error
	ReplaceTags(ctx context.Context, id int64, tags []string) error
	// The old key still finds the issue after a move.
	RememberKey(ctx context.Context, key string, id int64) error
	// There is one savepoint.
	Savepoint(ctx context.Context) error
	RollbackToSavepoint(ctx context.Context) error
	ReleaseSavepoint(ctx context.Context) error

	LinkTaskReads

	MoveOps
	VersionTaskOps
	ProjectTaskOps
	LabelTaskOps
	WorklogTaskOps
	SprintTaskTx
}

// The SetStatus of a workflow move also writes the closing mark and updated_at; SetSprintStatus only status.
type SprintTaskTx interface {
	// a missing issue is a read error
	TaskProject(ctx context.Context, task int64) (string, error)
	MoveTask(ctx context.Context, task int64, to *int64) error
	SetSprintStatus(ctx context.Context, task int64, status string) error
	DetachAll(ctx context.Context, sprint int64) error
}

type ProjectNumbers interface {
	ProjectReader
	// no number without a project
	NextSeq(ctx context.Context, project string) (*int64, error)
	// project prefix and number
	KeyOf(ctx context.Context, project string, seq *int64) (string, error)
}

type VersionNames interface {
	VersionReader
	// "—" if the version cannot be read
	VersionName(ctx context.Context, id int64) string
}

type TaskSprints interface {
	FilledSince(ctx context.Context, at string) (int64, bool, error)
	SprintRefReads
	SprintName(ctx context.Context, id int64) string
	// unclosed sprints
	SprintLoads(ctx context.Context) (map[int64]Load, error)
	SprintHead(ctx context.Context, id int64) (SprintHead, error)
}

// It has no queries or decisions of its own.
type TaskUnit interface {
	Sink
	Tasks() TaskTx
	Workflows() WorkflowReader
	Projects() ProjectNumbers
	Versions() VersionNames
	Sprints() TaskSprints
	Labels() LabelTx
	Links() LinkTx
	Checklists() Lists
	// Extensions is nil when no rule can be asked in this write.
	Extensions() RuleSession
	RuleGit(ctx context.Context, task int64, project string) (RuleGit, error)
	RuleFamily(ctx context.Context, task int64, parent *int64, project string) (RuleFamily, error)
	RuleBoard() RuleBoard
	Neighbours() NeighbourReads
	Audit(ctx context.Context, author, subject string, e i18n.M) error
	Stamp() string
}

type TaskUnits interface {
	Write(ctx context.Context, fn func(TaskUnit) error) error
}

type unitRules struct{ u TaskUnit }

func UnitRules(u TaskUnit) Rules { return Rules{R: unitRules{u}} }

func (r unitRules) ProjectState(ctx context.Context, key string) (bool, bool, error) {
	return r.u.Projects().ProjectState(ctx, key)
}

func (r unitRules) OpenProjectKeys(ctx context.Context) ([]string, error) {
	return r.u.Projects().OpenProjectKeys(ctx)
}

func (r unitRules) Versions() VersionReader { return r.u.Versions() }

func (r unitRules) TaskBySeq(ctx context.Context, prefix string, seq int64) (int64, bool, error) {
	return r.u.Tasks().TaskBySeq(ctx, prefix, seq)
}

func (r unitRules) TaskByOldKey(ctx context.Context, key string) (int64, bool, error) {
	return r.u.Tasks().TaskByOldKey(ctx, key)
}

func (r unitRules) ActiveSprint(ctx context.Context) (int64, string, bool, error) {
	return r.u.Sprints().ActiveSprint(ctx)
}

func (r unitRules) NextSprint(ctx context.Context) (int64, string, bool, error) {
	return r.u.Sprints().NextSprint(ctx)
}

func (r unitRules) SprintByID(ctx context.Context, id int64) (string, bool, error) {
	return r.u.Sprints().SprintByID(ctx, id)
}

func (r unitRules) SprintByName(ctx context.Context, name string) (int64, string, bool, error) {
	return r.u.Sprints().SprintByName(ctx, name)
}

func (r unitRules) OpenSprintNames(ctx context.Context) []string {
	return r.u.Sprints().OpenSprintNames(ctx)
}

func (r unitRules) LabelTx() LabelTx { return r.u.Labels() }

func (r unitRules) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return r.u.Audit(ctx, author, subject, e)
}

type scope struct {
	TaskTx
	Rules
	WorkflowReader
	Sink
	LinkTx
	Lists
	NeighbourReads
	u TaskUnit
}

// No queries or decisions, only delegation to the repositories.
func NewScope(u TaskUnit) Tx {
	return scope{TaskTx: u.Tasks(), Rules: UnitRules(u), WorkflowReader: u.Workflows(), Sink: u, LinkTx: u.Links(), Lists: u.Checklists(), NeighbourReads: u.Neighbours(), u: u}
}

func (s scope) ParentOf(ctx context.Context, id int64) (int64, error) {
	return s.TaskTx.ParentOf(ctx, id)
}

func (s scope) TaskLabel(ctx context.Context, id int64) string { return s.TaskTx.TaskLabel(ctx, id) }
func (s scope) Extensions() RuleSession                        { return s.u.Extensions() }
func (s scope) RuleGit(ctx context.Context, task int64, project string) (RuleGit, error) {
	return s.u.RuleGit(ctx, task, project)
}
func (s scope) RuleFamily(ctx context.Context, task int64, parent *int64, project string) (RuleFamily, error) {
	return s.u.RuleFamily(ctx, task, parent, project)
}
func (s scope) RuleBoard() RuleBoard          { return s.u.RuleBoard() }
func (s scope) Author(a string) string        { return AuthorOr(a) }
func (s scope) Stamp() string                 { return s.u.Stamp() }
func (s scope) RankOverflow(rank string) bool { return RankOverflow(rank) }

func (s scope) NextSeq(ctx context.Context, project string) (*int64, error) {
	return s.u.Projects().NextSeq(ctx, project)
}

func (s scope) KeyOf(ctx context.Context, project string, seq *int64) (string, error) {
	return s.u.Projects().KeyOf(ctx, project, seq)
}

func (s scope) VersionName(ctx context.Context, id int64) string {
	return s.u.Versions().VersionName(ctx, id)
}

func (s scope) FilledSince(ctx context.Context, at string) (int64, bool, error) {
	return s.u.Sprints().FilledSince(ctx, at)
}

func (s scope) SprintName(ctx context.Context, id int64) string {
	return s.u.Sprints().SprintName(ctx, id)
}

func (s scope) SprintLoads(ctx context.Context) (map[int64]Load, error) {
	return s.u.Sprints().SprintLoads(ctx)
}

func (s scope) SprintHead(ctx context.Context, id int64) (SprintHead, error) {
	return s.u.Sprints().SprintHead(ctx, id)
}

type TaskAccess struct {
	Tasks   TaskProjects
	Rights  ProjectRights
	Resolve func(ctx context.Context, ref string) (int64, error)
}

func (a TaskAccess) project(ctx context.Context, project, perm string) error {
	return a.Rights.Writer(ctx).Require(perm, project)
}

// Parent and blockers are links, so the edit is on their side.
func (a TaskAccess) CheckWrite(ctx context.Context, project string, parent int64, blockedBy []int64) error {
	if err := a.project(ctx, project, PermCreate); err != nil {
		return err
	}
	// Edited as its author, not by role: as in CheckLink, the other end then needs only comment.
	w := a.Rights.Writer(ctx)
	own := w != nil && !w.Can(PermEdit, project) && w.CanAuthor(PermEdit, project)
	for _, id := range append([]int64{parent}, blockedBy...) {
		if id == 0 {
			continue
		}
		err := CheckTask(ctx, a.Tasks, a.Rights, id, PermEdit)
		if err != nil && (!own || CheckTask(ctx, a.Tasks, a.Rights, id, PermComment) != nil) {
			return err
		}
	}
	return nil
}

// The first hidden or forbidden issue refuses all.
func (a TaskAccess) CheckIDs(ctx context.Context, perms []string, ids ...int64) error {
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if err := CheckTask(ctx, a.Tasks, a.Rights, id, perms...); err != nil {
			return err
		}
	}
	return nil
}

func (a TaskAccess) CheckUpdate(ctx context.Context, id int64, p Patch) error {
	if err := CheckTask(claiming(ctx, p.Assignee), a.Tasks, a.Rights, id, PatchPerms(p)...); err != nil {
		return err
	}
	return a.CheckTargets(ctx, p, id)
}

// A move needs create in the target project, a new or old parent needs edit on its side.
// The refusal is the same as for a missing issue.
func (a TaskAccess) CheckTargets(ctx context.Context, p Patch, ids ...int64) error {
	if a.Rights.Writer(ctx) == nil {
		return nil
	}
	if p.Project != nil {
		if v := strings.TrimSpace(*p.Project); v != "" {
			if err := a.project(ctx, v, PermCreate); err != nil {
				return err
			}
		}
	}
	if p.Parent != nil {
		var id int64
		if strings.TrimSpace(*p.Parent) != "" {
			var err error
			if id, err = a.Resolve(ctx, *p.Parent); err != nil {
				return err
			}
			if err := a.checkParent(ctx, id, ids); err != nil {
				return err
			}
		}
		return a.checkOldParents(ctx, id, ids)
	}
	return nil
}

// Replacing or clearing a parent changes the old one as unlinking does, so it asks for the same rights.
func (a TaskAccess) checkOldParents(ctx context.Context, next int64, ids []int64) error {
	for _, id := range ids {
		// an issue the writer may not see is refused by its own check
		if CheckTask(ctx, a.Tasks, a.Rights, id) != nil {
			continue
		}
		old, err := a.Tasks.ParentOf(ctx, id)
		if err != nil {
			return err
		}
		if old == 0 || old == next {
			continue
		}
		project, _, err := a.Tasks.ProjectOf(ctx, old)
		if err != nil {
			return err
		}
		if !a.Rights.Writer(ctx).CanSee(project) {
			return i18n.Forbidden("err.link.hidden_parent", a.Tasks.TaskLabel(ctx, id))
		}
		if err := a.checkParent(ctx, old, []int64{id}); err != nil {
			return err
		}
	}
	guard(ctx, func(ctx context.Context, tx TaskProjects) error {
		a.Tasks = tx
		return a.checkOldParents(ctx, next, ids)
	})
	return nil
}

// Edit on the parent, or comment on it for issues editable only as their assignee.
func (a TaskAccess) checkParent(ctx context.Context, parent int64, ids []int64) error {
	refusal := CheckTask(ctx, a.Tasks, a.Rights, parent, PermEdit)
	if refusal == nil || len(ids) == 0 {
		return refusal
	}
	for _, id := range ids {
		if CheckLink(ctx, a.Tasks, a.Rights, id, parent, false) != nil {
			return refusal
		}
	}
	return nil
}

// The right each Patch field needs, "" for none. A field without a row fails a test and needs administer.
// Assignee needs at least take; who may set whom is decided in the write transaction.
var patchRights = map[string]string{
	"Title": PermEdit, "Description": PermEdit, "Type": PermEdit, "Refs": PermEdit, "Tags": PermEdit,
	"Points": PermEdit, "Hours": PermEdit, "Remaining": PermEdit, "Fields": PermEdit, "Values": PermEdit, "Parent": PermEdit,
	"Priority": PermPlan, "Value": PermPlan, "Start": PermPlan, "Due": PermPlan, "Sprint": PermPlan,
	"FixVersion": PermPlan, "Project": PermPlan,
	"Assignee": PermTake,
	"Status":   PermTransition,
	"Comment":  PermComment,
	"Author":   "", "Reason": "", "IfUpdatedAt": "", "AckWarnings": "", "CreateLabels": "",
}

func PatchPerms(p Patch) []string {
	need := map[string]bool{}
	v := reflect.ValueOf(p)
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if v.Field(i).IsZero() || name == "Comment" && strings.TrimSpace(p.Comment) == "" {
			continue
		}
		perm, ok := patchRights[name]
		if !ok {
			perm = PermAdminister
		}
		need[perm] = true
	}
	var out []string
	for _, perm := range []string{PermTransition, PermComment, PermEdit, PermPlan, PermTake, PermAdminister} {
		if need[perm] {
			out = append(out, perm)
		}
	}
	if len(out) == 0 {
		out = []string{PermEdit}
	}
	return out
}

type taskWriter struct {
	TaskAccess
	units TaskUnits
}

func NewRepo(units TaskUnits, acc TaskAccess) Repo { return taskWriter{acc, units} }

func (w taskWriter) PrefetchRuleGit(ctx context.Context, ids []int64) map[int64]RuleGit {
	if p, ok := w.units.(RuleGitPrefetcher); ok {
		return p.PrefetchRuleGit(ctx, ids)
	}
	return nil
}

func (w taskWriter) Write(ctx context.Context, fn func(Tx) error) error {
	return w.units.Write(ctx, func(u TaskUnit) error { return fn(NewScope(u)) })
}

type PlanReads interface {
	TaskRef(ctx context.Context, ref string) (int64, error)
	Velocity(ctx context.Context) (float64, error)
}

// After a dry run they come from its transaction, otherwise they are read again in the order of ids.
func BatchedTasks(ctx context.Context, r TaskRepo, ids []int64, dry bool, out *BatchOut) ([]*Task, error) {
	if dry {
		return out.Preview, nil
	}
	got, err := r.List(ctx, TaskFilter{IDs: ids})
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*Task, len(got))
	for _, t := range got {
		byID[t.ID] = t
	}
	res := make([]*Task, 0, len(ids))
	for _, id := range ids {
		if t := byID[id]; t != nil {
			res = append(res, t)
		}
	}
	return res, nil
}
