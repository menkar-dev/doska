package service

import "github.com/menkar-dev/doska/internal/issue"

// JSON-форма DTO — контракт API, её стерегут эталоны.

// EntryDTO — запись журнала задачи наружу: комментарий автора или событие.
type EntryDTO struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"` // comment | event
	Author    string `json:"author"`
	Text      string `json:"text"`
	At        string `json:"at"`
	EditedAt  string `json:"edited_at,omitempty"`
	DeletedAt string `json:"deleted_at,omitempty"`
	DeletedBy string `json:"deleted_by,omitempty"`
	Revisions int    `json:"revisions,omitempty"` // сколько прежних текстов в истории
}

// RevisionDTO — прежний текст комментария.
type RevisionDTO struct {
	Text   string `json:"text"`
	Author string `json:"author"` // кто правил или удалил
	At     string `json:"at"`
	Action string `json:"action"` // edit | delete
	// PurgedAt — владелец стёр этот текст навсегда (Text пуст).
	PurgedAt string `json:"purged_at,omitempty"`
}

// CommentHistoryDTO — комментарий и его прежние тексты, старые первыми.
type CommentHistoryDTO struct {
	Entry     *EntryDTO     `json:"entry"`
	Revisions []RevisionDTO `json:"revisions"`
}

// ActivityDTO — запись журнала вместе с задачей.
type ActivityDTO struct {
	EntryDTO
	TaskID    int64  `json:"task_id"`
	TaskKey   string `json:"task_key,omitempty"`
	TaskTitle string `json:"task_title"`
	Project   string `json:"project"`
}

// ActivityQueryDTO — отбор ленты активности, как его присылает адаптер.
type ActivityQueryDTO struct {
	Project string
	Author  string
	Kind    string // comment | event; пусто — всё
	Before  int64  // записи старше этой (страница «дальше»)
	Limit   int
	// Постраничный режим REST: Limit уже проверен (без потолка), After/Asc — keyset по id,
	// WithTotal — посчитать записи без курсора, если читающему это можно знать.
	Page      bool
	After     int64
	Asc       bool
	WithTotal bool
}

func (q ActivityQueryDTO) model() issue.ActivityFilter {
	return issue.ActivityFilter{Project: q.Project, Author: q.Author, Kind: q.Kind, Before: q.Before, Limit: q.Limit,
		Page: q.Page, After: q.After, Asc: q.Asc, WithTotal: q.WithTotal}
}

// ActivityPageDTO — страница ленты: LastID — id последней выбранной записи до скрытия (по нему строится курсор),
// Total — число записей без курсора (-1, если не считали или читающему его знать нельзя).
type ActivityPageDTO struct {
	Items  []*ActivityDTO
	More   bool
	LastID int64
	Total  int
}

func entryDTO(e *issue.Entry) *EntryDTO {
	return &EntryDTO{ID: e.ID, Kind: e.Kind, Author: e.Author, Text: e.Text, At: e.At,
		EditedAt: e.EditedAt, DeletedAt: e.DeletedAt, DeletedBy: e.DeletedBy, Revisions: e.Revisions}
}

// EntryDTOs — журнал задачи в DTO; журнал, закрытый для читающего (nil), остаётся nil.
func EntryDTOs(es []issue.Entry) []EntryDTO {
	if es == nil {
		return nil
	}
	out := make([]EntryDTO, len(es))
	for i := range es {
		out[i] = *entryDTO(&es[i])
	}
	return out
}

func revisionDTOs(rs []issue.Revision) []RevisionDTO {
	out := make([]RevisionDTO, len(rs))
	for i, r := range rs {
		out[i] = RevisionDTO{Text: r.Text, Author: r.Author, At: r.At, Action: r.Action, PurgedAt: r.PurgedAt}
	}
	return out
}

func activityDTOs(as []*issue.Activity) []*ActivityDTO {
	out := make([]*ActivityDTO, len(as))
	for i, a := range as {
		out[i] = &ActivityDTO{EntryDTO: *entryDTO(&a.Entry), TaskID: a.TaskID, TaskKey: a.TaskKey, TaskTitle: a.TaskTitle, Project: a.Project}
	}
	return out
}
