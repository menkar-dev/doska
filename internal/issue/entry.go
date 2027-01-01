package issue

import (
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
)

// No JSON tags: service.EntryDTO and service.ActivityDTO are what goes out.

type Entry struct {
	ID     int64
	Task   int64 // set by reads of a single entry
	Kind   string
	Author string
	Text   string
	At     string
	// nil for comments and for events without a catalogue key
	Ev        *i18n.M
	Changes   []EntryChange
	EditedAt  string
	DeletedAt string
	DeletedBy string
	Revisions int
	History   []Revision
}

// Encoding that skips the DTO fails instead of silently changing the answer.
func (Entry) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Entry:not-encodable:use-service.EntryDTO")
}

// Text holds an event that did not parse.
type EntryChange struct {
	Field string
	From  string
	To    string
	Note  string
	Old   string // the previous text of a description or refs
	Text  string
	Added bool   // appeared for the first time
	Rule  string // of an extension whose rule did not work
	Key   string // of an own field
	Entry int64
	N     int
}

type Revision struct {
	Text   string
	Author string
	At     string
	Action string
	// Erased for good from the owner account; Text is empty.
	PurgedAt string
}

type Activity struct {
	Entry
	TaskID    int64
	TaskKey   string
	TaskTitle string
	Project   string
}

const ActivityMax = 200

type ActivityFilter struct {
	Project string // empty: all projects that are not archived, and issues without a project
	Author  string
	Kind    string // empty: all
	Before  int64  // entries older than this one
	Limit   int
	// Limit is already checked and has no cap; After and Asc give a keyset by id.
	Page      bool
	After     int64
	Asc       bool
	WithTotal bool
}

// LastID is taken before hiding, as the cursor is built on it. Total -1: not counted or not for this reader.
type ActivityPage struct {
	Items  []*Activity
	More   bool
	LastID int64
	Total  int
}

// Limit is the number of rows to read.
type FeedQuery struct {
	Project string
	Author  string
	Kind    string
	After   int64
	Before  int64
	Asc     bool
	Limit   int
	Total   bool
}
