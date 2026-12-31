package issue

import (
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Без JSON-тегов: наружу уходят service.EntryDTO и service.ActivityDTO.

type Entry struct {
	ID     int64
	Task   int64 // заполняют чтения одной записи
	Kind   string
	Author string
	Text   string
	At     string
	// nil у прежних записей и комментариев
	Ev        *i18n.M
	Changes   []EntryChange
	EditedAt  string
	DeletedAt string
	DeletedBy string
	Revisions int
	History   []Revision
}

// Забытое кодирование мимо DTO падает, а не меняет ответ молча.
func (Entry) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Entry:not-encodable:use-service.EntryDTO")
}

// Text — событие, которое не разобралось.
type EntryChange struct {
	Field string
	From  string
	To    string
	Note  string
	Old   string // прежний текст описания или ссылок
	Text  string
	Added bool   // появились впервые
	Rule  string // of an extension whose rule did not work
	Key   string // of an own field
	// the record and the place in it, set for the page
	Entry int64
	N     int
}

type Revision struct {
	Text   string
	Author string
	At     string
	Action string
	// Стёрт из учётной записи owner навсегда: Text пуст.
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
	Project string // пусто — все неархивные проекты (и задачи без проекта)
	Author  string
	Kind    string // пусто — всё
	Before  int64  // записи старше этой
	Limit   int
	// Limit уже проверен, без потолка; After/Asc — keyset по id.
	Page      bool
	After     int64
	Asc       bool
	WithTotal bool
}

// LastID — до скрытия (по нему строится курсор); Total -1 — не считали или читающему знать нельзя.
type ActivityPage struct {
	Items  []*Activity
	More   bool
	LastID int64
	Total  int
}

// Limit — сколько строк читать.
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
