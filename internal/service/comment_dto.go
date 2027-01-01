package service

import "github.com/menkar-dev/doska/internal/issue"

type EntryDTO struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Author    string `json:"author"`
	Text      string `json:"text"`
	At        string `json:"at"`
	EditedAt  string `json:"edited_at,omitempty"`
	DeletedAt string `json:"deleted_at,omitempty"`
	DeletedBy string `json:"deleted_by,omitempty"`
	Revisions int    `json:"revisions,omitempty"` // number of earlier texts
}

type RevisionDTO struct {
	Text     string `json:"text"`
	Author   string `json:"author"`
	At       string `json:"at"`
	Action   string `json:"action"`
	PurgedAt string `json:"purged_at,omitempty"`
}

type CommentHistoryDTO struct {
	Entry     *EntryDTO     `json:"entry"`
	Revisions []RevisionDTO `json:"revisions"`
}

type ActivityDTO struct {
	EntryDTO
	TaskID    int64  `json:"task_id"`
	TaskKey   string `json:"task_key,omitempty"`
	TaskTitle string `json:"task_title"`
	Project   string `json:"project"`
}

type ActivityQueryDTO struct {
	Project string
	Author  string
	Kind    string // comment or event; empty means both
	Before  int64  // entries older than this
	Limit   int
	// Limit is already validated and has no ceiling; After and Asc page by id.
	Page      bool
	After     int64
	Asc       bool
	WithTotal bool
}

func (q ActivityQueryDTO) model() issue.ActivityFilter {
	return issue.ActivityFilter{Project: q.Project, Author: q.Author, Kind: q.Kind, Before: q.Before, Limit: q.Limit,
		Page: q.Page, After: q.After, Asc: q.Asc, WithTotal: q.WithTotal}
}

// LastID is taken before hiding, for the cursor. Total is -1 when not counted or not for this reader to know.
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
