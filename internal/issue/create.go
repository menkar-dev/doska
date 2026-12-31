package issue

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Parent и BlockedBy создаются той же транзакцией: неверный номер — и задачи нет вовсе.
type NewTask struct {
	Type        string   `json:"type"` // пусто — task, а с родителем: в эпике task, иначе subtask
	FixVersion  string   `json:"fix_version"`
	Sprint      string   `json:"sprint"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Project     string   `json:"project"`
	Priority    string   `json:"priority"`
	Assignee    string   `json:"assignee"`
	Refs        string   `json:"refs"`
	Tags        []string `json:"tags"`
	Due         string   `json:"due"`
	Start       string   `json:"start_date"`
	Points      *int     `json:"estimate"`
	Hours       *float64 `json:"estimate_hours"`
	Value       *int     `json:"value"`
	Author      string   `json:"author"`
	Parent      int64    `json:"parent"`
	BlockedBy   []int64  `json:"blocked_by"`
	// Без него неизвестная метка — отказ.
	CreateLabels bool `json:"create_labels"`
	AckWarnings  bool `json:"ack_warnings"`
	// custom field values by key
	Values map[string]json.RawMessage `json:"fields"`
}

type Row struct {
	Title, Description, Status, Project string
	Priority                            int
	Assignee, Refs, Due, Start          string // пусто — NULL
	Author                              string // the signature; its account is stored
	Points                              *int
	Hours                               *float64
	Value                               *int
	Rank                                string
	Type                                string
	Seq                                 *int64
	FixVersion, Sprint                  *int64
	Done, NextSprint                    bool
	Custom                              string // empty — no values
}

type Created struct {
	Type      string
	Workflow  *workflow.Workflow
	Status    *workflow.WStatus
	ViaSprint bool // статус выбран правилом «спринт ⇔ статус»
	Points    *int
}

type Repo interface {
	CheckWrite(ctx context.Context, project string, parent int64, blockedBy []int64) error
	CheckUpdate(ctx context.Context, id int64, p Patch) error
	CheckTargets(ctx context.Context, p Patch, ids ...int64) error
	CheckIDs(ctx context.Context, perms []string, ids ...int64) error
	Write(ctx context.Context, fn func(Tx) error) error
}

type Reads interface {
	Lists
	RuleFacts
	Claims
	ValueReads
	Author(a string) string
	Stamp() string
	ProjectWritable(ctx context.Context, project string) error
	WorkflowReader
	ResolveVersion(ctx context.Context, project, ref string) (*int64, error)
	OpenVersion(ctx context.Context, id *int64) error
	VersionName(ctx context.Context, id int64) string
	ResolveSprint(ctx context.Context, ref string) (*int64, bool, error)
	SprintName(ctx context.Context, id int64) string
	LastAuthor(ctx context.Context, id int64) string
	Tags(ctx context.Context, id int64) ([]string, error)
	KeyOf(ctx context.Context, project string, seq *int64) (string, error)
	ResolveRef(ctx context.Context, ref string) (int64, error)
	ParentOf(ctx context.Context, id int64) (int64, error)
	// 0 — no user is linked.
	AssigneeID(ctx context.Context, id int64) (int64, error)
	AuthorID(ctx context.Context, id int64) (int64, error)
	// a user bears the unlinked assignee name
	Linkable(ctx context.Context, id int64) (bool, error)
}

// Откатываются, если решение дальше откажет; порядок вызовов определяет порядок отказов.
type Claims interface {
	EnsureLabels(ctx context.Context, tags []string, create bool, author string) error
	NextSeq(ctx context.Context, project string) (*int64, error)
	RememberKey(ctx context.Context, key string, id int64) error
}

// Записи без решений.
type Tx interface {
	// The sprint made of the draft that existed at that moment.
	FilledSince(ctx context.Context, at string) (id int64, found bool, err error)
	Reads
	ParentType(ctx context.Context, parent int64) (string, error)
	Sink

	NextRank(ctx context.Context) (string, error)
	Insert(ctx context.Context, r Row) (int64, error)
	AddTags(ctx context.Context, id int64, tags []string) error
	LinkTaskReads
	LinkTx
	RankOverflow(rank string) bool
	Rebalance(ctx context.Context) error
	// Сосед — кроме except; SetRank сдвигает updated_at.
	NeighborRank(ctx context.Context, rank string, except int64, below bool) (string, error)
	SetRank(ctx context.Context, id int64, rank string) error
	TaskLabel(ctx context.Context, id int64) string

	Current(ctx context.Context, id int64) (*State, error)
	RecentEvents(ctx context.Context, task int64, limit int) ([]LoggedEvent, error)

	Save(ctx context.Context, id int64, s State) error
	LinkAssignee(ctx context.Context, id int64) error
	Touch(ctx context.Context, id int64) error
	ReplaceTags(ctx context.Context, id int64, tags []string) error
	Snapshot(ctx context.Context, id int64) (*Task, error)

	// RollbackToSavepoint откатывает к единственной точке сохранения задачи; found у SprintOf — задача есть.
	Savepoint(ctx context.Context) error
	RollbackToSavepoint(ctx context.Context) error
	ReleaseSavepoint(ctx context.Context) error
	SprintLoads(ctx context.Context) (map[int64]Load, error)
	SprintHead(ctx context.Context, id int64) (SprintHead, error)
	SprintOf(ctx context.Context, id int64) (sprint *int64, found bool, err error)
	Preview(ctx context.Context, ids []int64) ([]*Task, error)
}

// newType is the named type, or the one the place in the hierarchy gives; the project must have it.
func newType(ctx context.Context, tx Tx, project, named string, parent int64) (string, error) {
	types, err := tx.Types(ctx)
	if err != nil {
		return "", err
	}
	typ, err := types.Norm(named)
	if err != nil {
		return "", err
	}
	set, err := tx.ProjectTypes(ctx, project)
	if err != nil {
		return "", err
	}
	if typ == "" {
		pt, err := tx.ParentType(ctx, parent)
		if err != nil {
			return "", err
		}
		level := -1
		if pt != "" {
			level = types.Level(pt)
		}
		typ = ChildType(types, set, level)
	}
	return typ, CheckProjectType(types, set, project, typ)
}

// Порядок проверок и записей важен: от него зависит, какой отказ получит клиент при двух ошибках сразу.
func Create(ctx context.Context, r Repo, n NewTask) (id int64, warned []string, err error) {
	ctx = Guarded(ctx)
	if err := r.CheckWrite(ctx, n.Project, n.Parent, n.BlockedBy); err != nil {
		return 0, nil, err
	}
	err = r.Write(ctx, func(tx Tx) error {
		var err error
		id, err = create(ctx, tx, n, &warned)
		return err
	})
	if err != nil {
		return 0, nil, err
	}
	return id, warned, nil
}

func create(ctx context.Context, tx Tx, n NewTask, warned *[]string) (int64, error) {
	n.Title = strings.TrimSpace(n.Title)
	if err := CheckTitle(n.Title); err != nil {
		return 0, err
	}
	if err := CheckText(i18n.Key("err.w.description"), n.Description); err != nil {
		return 0, err
	}
	if err := CheckText(i18n.Key("err.w.refs"), n.Refs); err != nil {
		return 0, err
	}
	n.Project = strings.TrimSpace(n.Project)
	n.Assignee = AssigneeValue(ctx, n.Assignee)
	if err := tx.ProjectWritable(ctx, n.Project); err != nil {
		return 0, err
	}
	w, err := WorkflowOf(ctx, tx, n.Project)
	if err != nil {
		return 0, err
	}
	if n.Status == "" {
		n.Status = w.InitialStatus().Key
	}
	st := w.Status(n.Status)
	if st == nil {
		return 0, w.UnknownStatusErr(n.Status)
	}
	// Иначе создание было бы переходом в обход процесса. Свои колонки проекта свободны: карточку заводят в любой.
	if st.Category != "backlog" && w.Project == "" {
		return 0, ruled(RuleCreateBacklog, i18n.Invalid("err.task.create_backlog",
			workflow.StatusNames(w.InitialStatuses()), st.Label, workflow.CategoryLabel(st.Category)))
	}
	// The first column of a simple project needs only create; any other is a move there.
	placed := w.Project != "" && st.Key != w.InitialStatus().Key
	prio, err := ParsePriority(n.Priority)
	if err != nil {
		return 0, err
	}
	n.Start = strings.TrimSpace(n.Start)
	if err := CheckDate(i18n.Key("err.w.start"), n.Start); err != nil {
		return 0, err
	}
	if err := CheckSpan(n.Start, n.Due); err != nil {
		return 0, err
	}
	if err := CheckDue(n.Due); err != nil {
		return 0, err
	}
	if n.Points != nil && *n.Points == 0 {
		n.Points = nil
	}
	if n.Points != nil {
		if err := CheckPoints(*n.Points); err != nil {
			return 0, err
		}
	}
	if n.Hours != nil && *n.Hours <= 0 {
		n.Hours = nil
	}
	if n.Hours != nil {
		if err := CheckHours(i18n.Key("err.w.estimate"), *n.Hours); err != nil {
			return 0, err
		}
	}
	if n.Value != nil && *n.Value == 0 {
		n.Value = nil
	}
	if n.Value != nil {
		if err := CheckValue(*n.Value); err != nil {
			return 0, err
		}
	}
	author := tx.Author(n.Author)
	typ, err := newType(ctx, tx, n.Project, n.Type, n.Parent)
	if err != nil {
		return 0, err
	}
	seq, err := tx.NextSeq(ctx, n.Project)
	if err != nil {
		return 0, err
	}
	fixv, err := tx.ResolveVersion(ctx, n.Project, n.FixVersion)
	if err != nil {
		return 0, err
	}
	if err := tx.OpenVersion(ctx, fixv); err != nil {
		return 0, err
	}
	spr, marked, err := tx.ResolveSprint(ctx, n.Sprint)
	if err != nil {
		return 0, err
	}
	named := st
	if marked {
		if workflow.IsClosed(st.Category) {
			return 0, i18n.Invalid("err.sprint.next_closed", n.Title)
		}
		to, err := SprintMoveStatus(w, Placed{Status: st.Key, StatusLabel: st.Label, Category: st.Category, Handle: n.Title}, nil)
		if err == nil && to != "" && !w.CanMove(st.Key, to) {
			via, _ := w.SprintLeaveVia(st.Key)
			err = ruled(RuleSprintPostpone, i18n.Invalid("err.sprint.move_first", n.Title, st.Label, w.Status(via).Label))
		}
		if err != nil {
			return 0, postponed(err)
		}
		if to != "" {
			n.Status, st = to, w.Status(to)
		}
	}
	// Заведённая сразу в спринт — To Do.
	viaSprint := false
	if spr != nil {
		to, err := SprintMoveStatus(w, Placed{Status: st.Key, Category: st.Category}, spr)
		if err != nil {
			return 0, err
		}
		if to != "" {
			n.Status, st, viaSprint = to, w.Status(to), true
		}
	}
	custom := ""
	if len(n.Values) > 0 {
		if custom, _, err = ApplyValues(ctx, tx, ValueEdit{Project: n.Project, Type: typ, Values: n.Values}); err != nil {
			return 0, err
		}
	}
	screen, err := requiredScreen(ctx, tx, n.Project, typ)
	if err != nil {
		return 0, err
	}
	for _, f := range screen {
		if !filledNew(n, custom, f.Key) {
			return 0, requiredError(f)
		}
	}

	// DoR проверяется как на переходе: у новой задачи отметок нет.
	var checkEvents []i18n.M
	started := st.Category != "backlog" && !(w.Project != "" && st.Key == w.InitialStatus().Key)
	rules := tx.Extensions() != nil
	if started || rules {
		fresh := &State{Type: typ, Title: n.Title, Description: n.Description, Project: n.Project, Priority: prio,
			Assignee: n.Assignee, Due: n.Due, Start: n.Start, Points: n.Points, Hours: n.Hours, Value: n.Value}
		if rules && spr != nil {
			fresh.SprintName = tx.SprintName(ctx, *spr)
		}
		if rules && fixv != nil {
			fresh.FixVersion = tx.VersionName(ctx, *fixv)
		}
		ask := stepsAsk{handle: i18n.Key("err.rules.new_issue"), who: author, custom: cmp.Or(custom, "{}"), tags: NormTags(n.Tags), blockers: n.BlockedBy, parent: &n.Parent, ack: n.AckWarnings, warned: warned}
		var steps []ruleStep
		simple := w.Project != ""
		if rules {
			steps = append(steps, ruleStep{event: luaapi.EventCreate, state: fresh, to: named, simple: simple})
			if spr != nil {
				steps = append(steps, ruleStep{event: luaapi.EventSprintEnter, sprint: fresh.SprintName, state: fresh, from: named, to: st, simple: simple})
			}
		}
		if started {
			steps = append(steps, ruleStep{event: luaapi.EventStatus, state: fresh, to: st, fromCat: "backlog", simple: simple})
		}
		if checkEvents, err = askRules(ctx, tx, ask, steps); err != nil {
			return 0, err
		}
	}

	rank, err := tx.NextRank(ctx)
	if err != nil {
		return 0, err
	}
	id, err := tx.Insert(ctx, Row{
		Title: n.Title, Description: n.Description, Status: n.Status, Project: n.Project, Priority: prio,
		Assignee: n.Assignee, Refs: n.Refs, Due: n.Due, Start: n.Start, Points: n.Points, Hours: n.Hours, Value: n.Value,
		Author: author, Rank: rank, Type: typ, Seq: seq, FixVersion: fixv, Sprint: spr, Done: workflow.IsClosed(st.Category), NextSprint: marked,
		Custom: custom,
	})
	if err != nil {
		return 0, err
	}
	if s := tx.Extensions(); s != nil {
		s.Created(id)
	}
	if placed {
		// @author counts for the account the card got
		by, err := tx.AuthorID(ctx, id)
		if err != nil {
			return 0, err
		}
		if !WriterOf(ctx).CanOn(PermTransition, n.Project, 0, by) {
			return 0, ForbiddenPerm(PermTransition, n.Project)
		}
	}
	tags := NormTags(n.Tags)
	if err := tx.EnsureLabels(ctx, tags, n.CreateLabels, author); err != nil {
		return 0, err
	}
	if err := tx.AddTags(ctx, id, tags); err != nil {
		return 0, err
	}
	created := &EntryAppended{Task: id, Author: author, Event: createdEvent(Created{Type: typ, Workflow: w, Status: st, ViaSprint: viaSprint, Points: n.Points})}
	if err := tx.Emit(ctx, created); err != nil {
		return 0, err
	}
	if marked {
		checkEvents = append(checkEvents, Ev("ev.chg", Fld("Sprint"), "—", i18n.Key("ev.v.next_sprint"), Paren(nil)))
	}
	if err := tx.Emit(ctx, &Mentioned{Task: id, Entry: created.ID, Author: author, Text: n.Description}); err != nil {
		return 0, err
	}
	for _, e := range checkEvents {
		if err := tx.Emit(ctx, &EntryAppended{Task: id, Author: author, Event: e}); err != nil {
			return 0, err
		}
	}
	if n.Parent != 0 {
		if _, err := AddLink(ctx, tx, id, "subtask_of", n.Parent, author); err != nil {
			return 0, err
		}
	}
	for _, b := range n.BlockedBy {
		if _, err := AddLink(ctx, tx, id, "blocked_by", b, author); err != nil {
			return 0, err
		}
	}
	if err := CheckTypes(ctx, tx, id); err != nil {
		return 0, err
	}
	if tx.RankOverflow(rank) {
		if err := tx.Rebalance(ctx); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func createdEvent(c Created) i18n.M {
	var why Paren
	if c.ViaSprint {
		why = Paren{i18n.Key("ev.why_sprint")}
	}
	if c.Points != nil {
		return Ev("ev.created_sp", Typ(c.Type), StOf(c.Workflow, c.Status), why, *c.Points)
	}
	return Ev("ev.created", Typ(c.Type), StOf(c.Workflow, c.Status), why)
}
