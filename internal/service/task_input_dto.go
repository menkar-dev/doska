package service

import "github.com/menkar-dev/doska/internal/issue"

// Входы записи задач: форма JSON та же, что у моделей issue.NewTask, Patch и BulkInput, — это контракт REST и MCP.

// TaskCreateDTO — вход создания задачи. Parent и BlockedBy создаются той же транзакцией: неверный номер — и задачи
// нет вовсе, а не задача без связи.
type TaskCreateDTO struct {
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
	// CreateLabels — завести метки, которых ещё нет; без него неизвестная метка — отказ со списком существующих.
	CreateLabels bool `json:"create_labels"`
	AckWarnings  bool `json:"ack_warnings"`
}

func (n TaskCreateDTO) model() issue.NewTask {
	return issue.NewTask{Type: n.Type, FixVersion: n.FixVersion, Sprint: n.Sprint, Title: n.Title, Description: n.Description,
		Status: n.Status, Project: n.Project, Priority: n.Priority, Assignee: n.Assignee, Refs: n.Refs, Tags: n.Tags, Due: n.Due,
		Start: n.Start, Points: n.Points, Hours: n.Hours, Value: n.Value, Author: n.Author, Parent: n.Parent, BlockedBy: n.BlockedBy,
		CreateLabels: n.CreateLabels, AckWarnings: n.AckWarnings}
}

// TaskPatchDTO — частичная правка задачи; nil — поле не трогаем. Обнулить оценку, ценность или часы — 0; срок —
// пустая строка. Отметки списков (Fields) — тот же тип входа, что и у правки в issue.
type TaskPatchDTO struct {
	Type        *string   `json:"type"`
	FixVersion  *string   `json:"fix_version"`     // номер или имя версии проекта; "" или "none" — снять
	Sprint      *string   `json:"sprint"`          // номер, имя или active; "" или "backlog" — убрать из спринта
	Remaining   *float64  `json:"remaining_hours"` // остаток, ч; 0 — ничего не осталось; пустая строка — снять (считать от оценки)
	Title       *string   `json:"title"`
	Description *string   `json:"description"`
	Status      *string   `json:"status"`
	Project     *string   `json:"project"`
	Priority    *string   `json:"priority"`
	Assignee    *string   `json:"assignee"`
	Refs        *string   `json:"refs"`
	Tags        *[]string `json:"tags"`
	Due         *string   `json:"due"`
	Start       *string   `json:"start_date"` // YYYY-MM-DD, пустая строка — снять
	Points      *int      `json:"estimate"`
	Hours       *float64  `json:"estimate_hours"`
	Value       *int      `json:"value"`
	// Fields — отметки чеклистов: {"cf_dod": {"check": [id], "uncheck": [id]}}.
	Fields map[string]issue.ChecklistOps `json:"fields"`
	// AckWarnings — подтверждение переходов с неотмеченными пунктами списков в режиме warn.
	AckWarnings bool   `json:"ack_warnings"`
	Author      string `json:"author"`
	Comment     string `json:"comment"` // ложится в журнал комментарием (причина блокировки и т. п.)
	Reason      string `json:"reason"`  // приписывается к событиям изменения полей, например «оценка агента»
	// IfUpdatedAt — updated_at, который видел клиент: если задачу с тех пор меняли, правка отклоняется.
	IfUpdatedAt string `json:"if_updated_at"`
	// CreateLabels — завести метки, которых ещё нет (см. TaskCreateDTO).
	CreateLabels bool `json:"create_labels"`
	// Parent — новый родитель (номер или ключ), "" — снять. Разбирается в UnmarshalJSON: число, строка и null
	// приходят как удобно.
	Parent *string `json:"-"`
}

// UnmarshalJSON терпит priority числом и estimate/value строкой из форм; разбор полей — тот же, что у модели правки.
func (p *TaskPatchDTO) UnmarshalJSON(b []byte) error {
	var m issue.Patch
	if err := m.UnmarshalJSON(b); err != nil {
		return err
	}
	*p = patchDTO(m)
	return nil
}

func patchDTO(m issue.Patch) TaskPatchDTO {
	return TaskPatchDTO{Type: m.Type, FixVersion: m.FixVersion, Sprint: m.Sprint, Remaining: m.Remaining, Title: m.Title,
		Description: m.Description, Status: m.Status, Project: m.Project, Priority: m.Priority, Assignee: m.Assignee, Refs: m.Refs,
		Tags: m.Tags, Due: m.Due, Start: m.Start, Points: m.Points, Hours: m.Hours, Value: m.Value, Fields: m.Fields,
		AckWarnings: m.AckWarnings, Author: m.Author, Comment: m.Comment, Reason: m.Reason, IfUpdatedAt: m.IfUpdatedAt,
		CreateLabels: m.CreateLabels, Parent: m.Parent}
}

func (p TaskPatchDTO) model() issue.Patch {
	return issue.Patch{Type: p.Type, FixVersion: p.FixVersion, Sprint: p.Sprint, Remaining: p.Remaining, Title: p.Title,
		Description: p.Description, Status: p.Status, Project: p.Project, Priority: p.Priority, Assignee: p.Assignee, Refs: p.Refs,
		Tags: p.Tags, Due: p.Due, Start: p.Start, Points: p.Points, Hours: p.Hours, Value: p.Value, Fields: p.Fields,
		AckWarnings: p.AckWarnings, Author: p.Author, Comment: p.Comment, Reason: p.Reason, IfUpdatedAt: p.IfUpdatedAt,
		CreateLabels: p.CreateLabels, Parent: p.Parent}
}

// FlexRefDTO — ссылка на задачу, которую присылают числом или строкой: 12, "12", "TSK-12".
type FlexRefDTO string

func (r *FlexRefDTO) UnmarshalJSON(b []byte) error {
	var ref issue.FlexRef
	if err := ref.UnmarshalJSON(b); err != nil {
		return err
	}
	if string(b) != "null" {
		*r = FlexRefDTO(ref)
	}
	return nil
}

// TaskBulkDTO — массовая правка полей. Пустое поле не трогается; sprint и fix_version "" не годятся (это «не менять») —
// снять: "backlog" / "none".
type TaskBulkDTO struct {
	IDs          []int64    `json:"-"`
	Status       string     `json:"status"`
	Category     string     `json:"category"`
	Assignee     *string    `json:"assignee"` // "" — снять исполнителя
	Priority     string     `json:"priority"`
	Sprint       string     `json:"sprint"`      // номер, имя, active; backlog — убрать из спринта
	FixVersion   string     `json:"fix_version"` // номер, имя; none — снять
	AddLabels    []string   `json:"add_labels"`
	RemoveLabels []string   `json:"remove_labels"`
	CreateLabels bool       `json:"create_labels"`
	Type         string     `json:"type"`     // task, bug, story, epic, subtask — правила смены типа те же, что у PATCH
	Estimate     *int       `json:"estimate"` // SP из шкалы; 0 — снять оценку
	Parent       FlexRefDTO `json:"parent"`   // номер или ключ родителя; none, 0 или "-" — снять
	Comment      string     `json:"comment"`
	Author       string     `json:"author"`
	// DryRun — те же проверки в транзакции, которая откатывается: без записи, истории, аудита и уведомлений.
	DryRun      bool `json:"dry_run"`
	AckWarnings bool `json:"ack_warnings"`
}

func (b TaskBulkDTO) model() issue.BulkInput {
	return issue.BulkInput{IDs: b.IDs, Status: b.Status, Category: b.Category, Assignee: b.Assignee, Priority: b.Priority,
		Sprint: b.Sprint, FixVersion: b.FixVersion, AddLabels: b.AddLabels, RemoveLabels: b.RemoveLabels, CreateLabels: b.CreateLabels,
		Type: b.Type, Estimate: b.Estimate, Parent: issue.FlexRef(b.Parent), Comment: b.Comment, Author: b.Author,
		DryRun: b.DryRun, AckWarnings: b.AckWarnings}
}
