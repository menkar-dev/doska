package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// NewTask — то, что можно задать при создании. Parent и BlockedBy создаются той же
// транзакцией: неверный номер — и задачи нет вовсе, а не задача без связи.
type NewTask struct {
	Type        string   `json:"type"`        // пусто — task, а с родителем: в эпике task, иначе subtask
	FixVersion  string   `json:"fix_version"` // номер или имя версии проекта
	Sprint      string   `json:"sprint"`      // номер, имя или active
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
	// CreateLabels — завести метки, которых ещё нет; без него неизвестная
	// метка — отказ со списком существующих.
	CreateLabels bool `json:"create_labels"`
	AckWarnings  bool `json:"ack_warnings"`
}

// Row — строка новой задачи, как её пишет хранилище.
type Row struct {
	Title, Description, Status, Project string
	Priority                            int
	Assignee, Refs, Due, Start          string // пусто — NULL у Due и Start
	Points                              *int
	Hours                               *float64
	Value                               *int
	Rank                                string
	Type                                string
	Seq                                 *int64
	FixVersion, Sprint                  *int64
	Done                                bool
}

// Created — то, что журнал пишет о новой задаче.
type Created struct {
	Type      string
	Workflow  *workflow.Workflow
	Status    *workflow.WStatus
	ViaSprint bool // статус выбран правилом «спринт ⇔ статус»
	Points    *int
}

// Repo — хранилище глазами создания: проверка прав до единицы работы и сама единица.
type Repo interface {
	CheckWrite(ctx context.Context, project string, parent int64, blockedBy []int64) error
	// CheckUpdate — права на запись в задачу, проект назначения и нового родителя.
	CheckUpdate(ctx context.Context, id int64, p Patch) error
	// CheckTargets — права на проект назначения и нового родителя правки; CheckIDs — на запись в задачи списка.
	CheckTargets(ctx context.Context, p Patch) error
	CheckIDs(ctx context.Context, ids ...int64) error
	Write(ctx context.Context, fn func(Tx) error) error
}

// Tx — репозиторий задач внутри единицы работы: чтения для решений и записи без решений.
type Tx interface {
	ProjectWritable(project string) error
	Workflow(project string) (*workflow.Workflow, error)
	DefaultChildType(parent int64) (string, error)
	NextSeq(project string) (*int64, error)
	ResolveVersion(project, ref string) (*int64, error)
	OpenVersion(id *int64) error
	ResolveSprint(ref string) (*int64, error)
	Lists
	Author(a string) string
	// Sink — побочные эффекты записи (журнал, упоминания, блокеры, уведомления) событиями той же единицы работы.
	Sink

	// NextRank — ранг в конец бэклога; Insert пишет строку и теги, RankOverflow говорит, пора ли пересчитать ранги.
	NextRank() (string, error)
	Insert(r Row) (int64, error)
	EnsureLabels(tags []string, create bool, author string) error
	AddTags(id int64, tags []string) error
	Link(id int64, kind string, other int64, author string) error
	TypeConflict(id int64) error
	RankOverflow(rank string) bool
	Rebalance() error
	// Перенос в бэклоге: ближайший ранг ниже (below) или выше rank среди задач, кроме except, — пусто, если соседа нет;
	// SetRank пишет ранг и сдвигает updated_at; TaskLabel — «KEY» или «#номер» для сообщений.
	NeighborRank(rank string, except int64, below bool) (string, error)
	SetRank(id int64, rank string) error
	TaskLabel(id int64) string

	// Правка. Чтения — для решений. NextSeq и RememberKey занимают номер и ключ при переносе в другой
	// проект: единица работы откатывается целиком, если решение дальше откажет.
	Current(id int64) (*State, error)
	LastAuthor(id int64) string
	Tags(id int64) ([]string, error)
	WorkflowByID(id int64) (*workflow.Workflow, error)
	KeyOf(project string, seq *int64) (string, error)
	RememberKey(key string, id int64) error
	VersionName(id int64) string
	SprintName(id int64) string
	ResolveRef(ref string) (int64, error)
	ParentOf(id int64) (int64, error)
	Stamp() string
	ApplyChecks(project, custom string, ops map[string]ChecklistOps, author string) (string, []i18n.M, error)

	// Правка. Записи: решений в них нет.
	Save(id int64, s State) error
	Touch(id int64) error
	ReplaceTags(id int64, tags []string) error
	RemoveParent(parent, id int64, author string) error
	// Snapshot — задача «до» для ответа адаптера; тип знает адаптер.
	Snapshot(id int64) (any, error)

	// Пакет. Savepoint открывает единственную точку сохранения задачи: RollbackToSavepoint откатывает
	// к ней, ReleaseSavepoint снимает. SprintLoads и SprintHead — чтения для итогов спринтов, Preview —
	// задачи «после» пробного прогона для ответа адаптера, SprintOf — спринт задачи (found — задача есть).
	Savepoint() error
	RollbackToSavepoint() error
	ReleaseSavepoint() error
	SprintLoads() (map[int64]Load, error)
	SprintHead(id int64) (SprintHead, error)
	SprintOf(id int64) (sprint *int64, found bool, err error)
	Preview(ids []int64) (any, error)
}

// Create создаёт задачу одной единицей работы и возвращает номер и предупреждения DoR.
// Порядок проверок и записей — тот же, что был в хранилище: отказ при двух ошибках сразу не меняется.
func Create(ctx context.Context, r Repo, n NewTask) (id int64, warned []string, err error) {
	if err := r.CheckWrite(ctx, n.Project, n.Parent, n.BlockedBy); err != nil {
		return 0, nil, err
	}
	err = r.Write(ctx, func(tx Tx) error {
		var err error
		id, err = create(tx, n, &warned)
		return err
	})
	if err != nil {
		return 0, nil, err
	}
	return id, warned, nil
}

func create(tx Tx, n NewTask, warned *[]string) (int64, error) {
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
	if err := tx.ProjectWritable(n.Project); err != nil {
		return 0, err
	}
	w, err := tx.Workflow(n.Project)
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
	// Новая задача — только в бэклог: иначе создание было бы переходом в
	// обход процесса («сразу готово»). Дальше — обычными переходами.
	if st.Category != "backlog" {
		return 0, i18n.Invalid("err.task.create_backlog",
			workflow.StatusNames(w.InitialStatuses()), st.Label, workflow.CategoryLabel(st.Category))
	}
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
	typ, err := NormType(n.Type)
	if err != nil {
		return 0, err
	}
	if typ == "" {
		if typ, err = tx.DefaultChildType(n.Parent); err != nil {
			return 0, err
		}
	}
	seq, err := tx.NextSeq(n.Project)
	if err != nil {
		return 0, err
	}
	fixv, err := tx.ResolveVersion(n.Project, n.FixVersion)
	if err != nil {
		return 0, err
	}
	if err := tx.OpenVersion(fixv); err != nil {
		return 0, err
	}
	spr, err := tx.ResolveSprint(n.Sprint)
	if err != nil {
		return 0, err
	}
	// Заведённая сразу в спринт — как взятая в него из бэклога: To Do.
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
	// Создание сразу в спринт — выход из Backlog: у новой задачи нет отметок, DoR проверяется как на переходе.
	var checkEvents []i18n.M
	if st.Category != "backlog" {
		if checkEvents, err = CheckTransition(tx, n.AckWarnings, warned, n.Project, "{}", "backlog", st.Category, i18n.Key("err.rules.new_issue")); err != nil {
			return 0, err
		}
	}

	rank, err := tx.NextRank()
	if err != nil {
		return 0, err
	}
	id, err := tx.Insert(Row{
		Title: n.Title, Description: n.Description, Status: n.Status, Project: n.Project, Priority: prio,
		Assignee: n.Assignee, Refs: n.Refs, Due: n.Due, Start: n.Start, Points: n.Points, Hours: n.Hours, Value: n.Value,
		Rank: rank, Type: typ, Seq: seq, FixVersion: fixv, Sprint: spr, Done: workflow.IsClosed(st.Category),
	})
	if err != nil {
		return 0, err
	}
	tags := NormTags(n.Tags)
	if err := tx.EnsureLabels(tags, n.CreateLabels, author); err != nil {
		return 0, err
	}
	if err := tx.AddTags(id, tags); err != nil {
		return 0, err
	}
	created := &EntryAppended{Task: id, Author: author, Event: createdEvent(Created{Type: typ, Workflow: w, Status: st, ViaSprint: viaSprint, Points: n.Points})}
	if err := tx.Emit(created); err != nil {
		return 0, err
	}
	if err := tx.Emit(&Mentioned{Task: id, Entry: created.ID, Author: author, Text: n.Description}); err != nil {
		return 0, err
	}
	for _, e := range checkEvents {
		if err := tx.Emit(&EntryAppended{Task: id, Author: author, Event: e}); err != nil {
			return 0, err
		}
	}
	if n.Parent != 0 {
		if err := tx.Link(id, "subtask_of", n.Parent, author); err != nil {
			return 0, err
		}
	}
	for _, b := range n.BlockedBy {
		if err := tx.Link(id, "blocked_by", b, author); err != nil {
			return 0, err
		}
	}
	if err := tx.TypeConflict(id); err != nil {
		return 0, err
	}
	if tx.RankOverflow(rank) {
		if err := tx.Rebalance(); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// createdEvent — запись журнала о новой задаче.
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
