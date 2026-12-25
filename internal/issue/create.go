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
	Done, NextSprint                    bool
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
	// CheckTargets — права на проект назначения и нового родителя правки; CheckIDs — права perms на задачи списка.
	CheckTargets(ctx context.Context, p Patch) error
	CheckIDs(ctx context.Context, perms []string, ids ...int64) error
	Write(ctx context.Context, fn func(Tx) error) error
}

// Reads — чтения, на которых решает правка: ни одной записи, кроме Claims.
type Reads interface {
	Lists
	Claims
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
}

// Claims — единственные записи внутри решения: занимают метки, номер и ключ при переносе в другой проект.
// Единица работы откатывается целиком, если решение дальше откажет; порядок вызовов определяет порядок отказов.
type Claims interface {
	EnsureLabels(ctx context.Context, tags []string, create bool, author string) error
	NextSeq(ctx context.Context, project string) (*int64, error)
	RememberKey(ctx context.Context, key string, id int64) error
}

// Tx — репозиторий задач внутри единицы работы: чтения для решений и записи без решений.
type Tx interface {
	Reads
	DefaultChildType(ctx context.Context, parent int64) (string, error)
	// Sink — побочные эффекты записи (журнал, упоминания, блокеры, уведомления) событиями той же единицы работы.
	Sink

	// NextRank — ранг в конец бэклога; Insert пишет строку и теги, RankOverflow говорит, пора ли пересчитать ранги.
	NextRank(ctx context.Context) (string, error)
	Insert(ctx context.Context, r Row) (int64, error)
	AddTags(ctx context.Context, id int64, tags []string) error
	LinkTaskReads
	LinkTx
	RankOverflow(rank string) bool
	Rebalance(ctx context.Context) error
	// Перенос в бэклоге: ближайший ранг ниже (below) или выше rank среди задач, кроме except, — пусто, если соседа нет;
	// SetRank пишет ранг и сдвигает updated_at; TaskLabel — «KEY» или «#номер» для сообщений.
	NeighborRank(ctx context.Context, rank string, except int64, below bool) (string, error)
	SetRank(ctx context.Context, id int64, rank string) error
	TaskLabel(ctx context.Context, id int64) string

	// Правка: задача для решения, затем записи.
	Current(ctx context.Context, id int64) (*State, error)

	// Правка. Записи: решений в них нет.
	Save(ctx context.Context, id int64, s State) error
	Touch(ctx context.Context, id int64) error
	ReplaceTags(ctx context.Context, id int64, tags []string) error
	// Snapshot — задача «до» с вычисляемыми полями, для ответа адаптера.
	Snapshot(ctx context.Context, id int64) (*Task, error)

	// Пакет. Savepoint открывает единственную точку сохранения задачи: RollbackToSavepoint откатывает
	// к ней, ReleaseSavepoint снимает. SprintLoads и SprintHead — чтения для итогов спринтов, Preview —
	// задачи «после» пробного прогона для ответа адаптера, SprintOf — спринт задачи (found — задача есть).
	Savepoint(ctx context.Context) error
	RollbackToSavepoint(ctx context.Context) error
	ReleaseSavepoint(ctx context.Context) error
	SprintLoads(ctx context.Context) (map[int64]Load, error)
	SprintHead(ctx context.Context, id int64) (SprintHead, error)
	SprintOf(ctx context.Context, id int64) (sprint *int64, found bool, err error)
	Preview(ctx context.Context, ids []int64) ([]*Task, error)
}

// Create создаёт задачу одной единицей работы и возвращает номер и предупреждения DoR.
// Порядок проверок и записей — тот же, что был в хранилище: отказ при двух ошибках сразу не меняется.
func Create(ctx context.Context, r Repo, n NewTask) (id int64, warned []string, err error) {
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
		if typ, err = tx.DefaultChildType(ctx, n.Parent); err != nil {
			return 0, err
		}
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
	if marked {
		if workflow.IsClosed(st.Category) {
			return 0, i18n.Invalid("err.sprint.next_closed", n.Title)
		}
		to, err := SprintMoveStatus(w, Placed{Status: st.Key, StatusLabel: st.Label, Category: st.Category, Handle: n.Title}, nil)
		if err != nil {
			return 0, err
		}
		if to != "" {
			n.Status, st = to, w.Status(to)
		}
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
		if checkEvents, err = CheckTransition(ctx, tx, n.AckWarnings, warned, n.Project, "{}", "backlog", st.Category, i18n.Key("err.rules.new_issue")); err != nil {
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
		Rank: rank, Type: typ, Seq: seq, FixVersion: fixv, Sprint: spr, Done: workflow.IsClosed(st.Category), NextSprint: marked,
	})
	if err != nil {
		return 0, err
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
