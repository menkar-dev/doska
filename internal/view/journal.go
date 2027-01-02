package view

import (
	"strings"

	"github.com/menkar-dev/doska/internal/service"
)

// one path for REST comments/events and MCP get_task

// chronological, as in Log
type EntryFilter struct {
	Kinds       map[string]bool // empty means any
	Author      string          // case is ignored
	Role        string          // AuthorHasRole, empty means any
	RoleOf      map[string]string
	SkipDeleted bool
	Limit       int // <0 is no limit, else the last Limit
}

// ascending
func SelectEntries(log []service.EntryDTO, f EntryFilter) []int {
	var idx []int
	for i, e := range log {
		if len(f.Kinds) > 0 && !f.Kinds[e.Kind] {
			continue
		}
		if f.Author != "" && !strings.EqualFold(e.Author, f.Author) {
			continue
		}
		if f.Role != "" && !AuthorHasRole(e.Author, f.Role, f.RoleOf) {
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

// max 0 does not cut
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

type JournalPage struct {
	Items   []map[string]any
	HasMore bool
	Total   int   // matching the filter
	LastID  int64 // base of the cursor
}

type JournalReq struct {
	Desc     bool
	After    int64
	HasAfter bool
	Limit    int
	MaxText  int
}

// Continues from the last entry id, so entries added between pages cause no gaps or duplicates.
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
