package issue

import (
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Журнал задачи: запись — комментарий автора или событие (статус, поля, связи). Модели без JSON-тегов,
// наружу уходят service.EntryDTO и service.ActivityDTO.

// Entry — запись журнала задачи.
type Entry struct {
	ID     int64
	Task   int64  // номер задачи: заполняют чтения одной записи
	Kind   string // comment | event
	Author string
	Text   string
	At     string
	// Ev — событие с ключом: ключ и аргументы; у прежних записей и комментариев nil.
	Ev *i18n.M
	// Changes — события с ключом, разобранные на изменения полей для ленты задачи.
	Changes []EntryChange
	// Правка и удаление комментариев.
	EditedAt  string
	DeletedAt string
	DeletedBy string
	Revisions int // сколько прежних текстов в истории
	History   []Revision
}

// MarshalJSON не даёт закодировать модель мимо DTO: забытое место падает, а не меняет ответ молча.
func (Entry) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Entry:not-encodable:use-service.EntryDTO")
}

// EntryChange — одно изменение поля в ленте задачи. Text — событие, которое не разобралось
// (связи, вложения, наблюдатели…): показывается как есть.
type EntryChange struct {
	Field string
	From  string
	To    string
	Note  string // «(причина)» после значения
	Old   string // прежний текст описания или ссылок
	Text  string
	Added bool // описание или ссылки появились впервые
}

// Revision — прежний текст комментария.
type Revision struct {
	Text   string
	Author string // кто правил или удалил
	At     string
	Action string // edit | delete
	// PurgedAt — владелец стёр этот текст навсегда (Text пуст).
	PurgedAt string
}

// Activity — запись журнала вместе с задачей.
type Activity struct {
	Entry
	TaskID    int64
	TaskKey   string
	TaskTitle string
	Project   string
}

// ActivityMax — потолок страницы ленты вне постраничного режима.
const ActivityMax = 200

// ActivityFilter — отбор ленты активности.
type ActivityFilter struct {
	Project string // ключ; пусто — все неархивные проекты (и задачи без проекта)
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

// ActivityPage — страница ленты: LastID — id последней выбранной записи до скрытия (по нему строится курсор),
// Total — число записей без курсора (-1, если не считали или читающему его знать нельзя).
type ActivityPage struct {
	Items  []*Activity
	More   bool
	LastID int64
	Total  int
}

// FeedQuery — выборка репозитория: фильтр уже нормализован, Limit — сколько строк читать.
type FeedQuery struct {
	Project string
	Author  string
	Kind    string
	After   int64
	Before  int64
	Asc     bool
	Limit   int
	Total   bool // посчитать записи без курсора
}
