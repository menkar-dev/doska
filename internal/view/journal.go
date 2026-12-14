package view

import (
	"strings"

	"github.com/menkar-dev/doska/internal/service"
)

// Чтение журнала карточки: один путь и для REST-ресурсов comments/events,
// и для журнала внутри ReadDetail (MCP get_task).

// EntryFilter — отбор записей журнала. Порядок — хронологический, как в Log.
type EntryFilter struct {
	Kinds       map[string]bool // пусто — любые
	Author      string          // пусто — любой; без учёта регистра
	Role        string          // claude-<роль> или claude-<роль>-*; пусто — любой
	SkipDeleted bool            // без удалённых комментариев
	Limit       int             // <0 — без предела; иначе последние Limit
}

// SelectEntries возвращает индексы подходящих записей по возрастанию.
func SelectEntries(log []service.EntryDTO, f EntryFilter) []int {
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
		idx = append(idx, i)
	}
	if f.Limit >= 0 && len(idx) > f.Limit {
		idx = idx[len(idx)-f.Limit:]
	}
	return idx
}

// EntryMap — запись журнала для ответа; текст комментария режется до max (0 — не режется).
func EntryMap(e service.EntryDTO, max int) (map[string]any, error) {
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

// JournalPage — страница журнала в порядке выдачи; курсор и конверт ответа собирает web.
type JournalPage struct {
	Items   []map[string]any
	HasMore bool
	Total   int   // сколько записей подходит фильтру
	LastID  int64 // id последней записи страницы — основа курсора
}

// JournalReq — параметры страницы: порядок, id записи, после которой продолжать (HasAfter), limit, max_text.
type JournalReq struct {
	Desc     bool // новые сначала
	After    int64
	HasAfter bool
	Limit    int
	MaxText  int
}

// ReadJournal собирает страницу журнала одного вида (comment или event).
// Продолжение по id последней выданной записи: дописанное между страницами не даёт ни пропусков, ни дублей.
func ReadJournal(log []service.EntryDTO, kind string, f EntryFilter, r JournalReq) (*JournalPage, error) {
	f.Kinds, f.Limit = map[string]bool{kind: true}, -1
	all := SelectEntries(log, f)
	rest := make([]int, 0, len(all))
	for n := range all {
		i := all[n]
		if r.Desc {
			i = all[len(all)-1-n]
		}
		if r.HasAfter && ((r.Desc && log[i].ID >= r.After) || (!r.Desc && log[i].ID <= r.After)) {
			continue
		}
		rest = append(rest, i)
	}
	p := &JournalPage{Total: len(all)}
	if len(rest) > r.Limit {
		rest, p.HasMore = rest[:r.Limit], true
	}
	p.Items = make([]map[string]any, 0, len(rest))
	for _, i := range rest {
		em, err := EntryMap(log[i], r.MaxText)
		if err != nil {
			return nil, err
		}
		p.Items = append(p.Items, em)
		p.LastID = log[i].ID
	}
	return p, nil
}
