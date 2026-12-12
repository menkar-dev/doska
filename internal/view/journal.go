package view

import (
	"strings"

	"github.com/menkar-dev/doska/internal/store"
)

// Чтение журнала карточки: один путь и для REST-ресурсов comments/events,
// и для журнала внутри ReadDetail (MCP get_task).

// EntryFilter — отбор записей журнала. Порядок — хронологический, как в Log.
type EntryFilter struct {
	Kinds  map[string]bool // пусто — любые
	Author string          // пусто — любой; без учёта регистра
	Role   string          // claude-<роль> или claude-<роль>-*; пусто — любой
	// Before/After заданы флагами: After=0 значит «с начала журнала».
	Before, After       int64
	HasBefore, HasAfter bool
	SkipDeleted         bool // без удалённых комментариев
	Limit               int  // <0 — без предела; иначе: при After первые Limit, иначе последние Limit
}

// SelectEntries возвращает индексы подходящих записей по возрастанию.
func SelectEntries(log []store.Entry, f EntryFilter) []int {
	var idx []int
	for i, e := range log {
		if len(f.Kinds) > 0 && !f.Kinds[e.Kind] {
			continue
		}
		if f.Author != "" && !strings.EqualFold(e.Author, f.Author) {
			continue
		}
		if f.Role != "" && !AuthorHasRole(e.Author, f.Role) {
			continue
		}
		if f.SkipDeleted && e.DeletedAt != "" {
			continue
		}
		if (f.HasBefore && e.ID >= f.Before) || (f.HasAfter && e.ID <= f.After) {
			continue
		}
		idx = append(idx, i)
	}
	switch {
	case f.Limit < 0 || len(idx) <= f.Limit:
	case f.HasAfter:
		idx = idx[:f.Limit]
	default:
		idx = idx[len(idx)-f.Limit:]
	}
	return idx
}

// EntryMap — запись журнала для ответа; текст комментария режется до max (0 — не режется).
func EntryMap(e store.Entry, max int) (map[string]any, error) {
	em, err := ToMap(e)
	if err != nil {
		return nil, err
	}
	if e.Kind == "comment" {
		if t, cut := cutText(e.Text, max); cut {
			em["text"], em["truncated"] = t, true
		}
	}
	return em, nil
}

// JournalPage — ответ ресурсов comments/events: страница записей и сколько подходит фильтру всего.
type JournalPage struct {
	Items []map[string]any `json:"items"`
	Total int              `json:"total"`
	// HasMore — есть ещё записи в сторону движения (до первой при before/по умолчанию, после последней при after).
	HasMore bool `json:"has_more"`
}

// ReadJournal собирает страницу журнала одного вида (comment или event).
func ReadJournal(log []store.Entry, kind string, f EntryFilter, maxText int) (*JournalPage, error) {
	f.Kinds = map[string]bool{kind: true}
	all := SelectEntries(log, EntryFilter{Kinds: f.Kinds, Author: f.Author, Role: f.Role, Limit: -1})
	idx := SelectEntries(log, f)
	p := &JournalPage{Items: make([]map[string]any, 0, len(idx)), Total: len(all)}
	for _, i := range idx {
		em, err := EntryMap(log[i], maxText)
		if err != nil {
			return nil, err
		}
		p.Items = append(p.Items, em)
	}
	if len(idx) > 0 {
		if f.HasAfter {
			p.HasMore = log[idx[len(idx)-1]].ID != log[all[len(all)-1]].ID
		} else {
			p.HasMore = log[idx[0]].ID != log[all[0]].ID
		}
	}
	return p, nil
}
