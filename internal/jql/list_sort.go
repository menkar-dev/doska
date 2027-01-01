package jql

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// ORDER BY is rewritten by lexer positions, so "order by" inside quotes is not taken for a sort.

type ListCol struct {
	Key   string
	Label string
	Order string // empty: not sortable
	Desc  bool   // first click sorts descending
	Num   bool
	Hide  bool // hidden on a narrow screen
	Fixed bool // cannot be turned off in "Columns"
	// a column of a custom field: named by its field, off until it is turned on in «Columns»
	Custom bool
}

// ok is false when parsing fails or there is no sort (head is then the whole query).
func jqlOrderSplit(src string) (head, field string, desc, ok bool) {
	src = strings.TrimSpace(src)
	toks, err := LexJQL(src)
	if err != nil {
		return src, "", false, false
	}
	rs := []rune(src)
	for i := 0; i+1 < len(toks); i++ {
		if !toks[i].is("order") || !toks[i+1].is("by") {
			continue
		}
		head = strings.TrimSpace(string(rs[:toks[i].pos-1]))
		if i+2 < len(toks) && (toks[i+2].kind == jWord || toks[i+2].kind == jStr) {
			field = orderAlias(toks[i+2].S)
			desc = i+3 < len(toks) && toks[i+3].is("desc")
		}
		return head, field, desc, true
	}
	return src, "", false, false
}

type ListHead struct {
	ListCol
	URL    string // empty: not sortable or the query did not parse
	Sorted bool
	Desc   bool
}

// dates sort descending first
func ListHeads(src string, archived bool, custom []ListCol) []ListHead {
	head, cur, curDesc, hasOrder := jqlOrderSplit(src)
	_, err := LexJQL(strings.TrimSpace(src))
	for _, c := range custom {
		if strings.EqualFold(cur, c.Label) {
			cur = c.Key
		}
	}
	cols := append(slices.Clone(ListCols), custom...)
	out := make([]ListHead, len(cols))
	for i, c := range cols {
		h := ListHead{ListCol: c}
		if c.Order != "" && err == nil {
			h.Sorted = hasOrder && cur == orderAlias(c.Order)
			h.Desc = h.Sorted && curDesc
			desc := c.Desc
			if h.Sorted {
				desc = !curDesc
			}
			q := strings.TrimSpace(head + " ORDER BY " + c.Order)
			if desc {
				q += " DESC"
			}
			v := url.Values{"jql": {q}}
			if archived {
				v.Set("archived_projects", "1")
			}
			h.URL = "/search?" + v.Encode()
		}
		out[i] = h
	}
	return out
}

func Ago(stamp string) string {
	t, err := time.Parse(store.TimeLayout, stamp)
	if err != nil {
		return stamp
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " h ago"
	case d < 48*time.Hour:
		return "yesterday"
	case t.Year() == time.Now().Year():
		return t.In(time.Local).Format("Jan 2")
	}
	return t.In(time.Local).Format("Jan 2, 2006")
}
