package web

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// issues of the board's own selection that stand in hidden columns
func hiddenOnBoard(tasks []*store.Task, layout []service.ColumnSlot, backlog, cancelled, panel bool) []*store.Task {
	off := map[string]bool{}
	for _, s := range layout {
		if s.Hidden(backlog, cancelled, panel) {
			off[s.Status.Key] = true
		}
	}
	var away []*store.Task
	for _, t := range tasks {
		if off[t.Status] {
			away = append(away, t)
		}
	}
	return away
}

// The link names exactly the hidden issues of the board, or there is none. A list of keys does that whatever
// narrowed the board. When it is too long for a query, project, statuses and sprint say the same only on a
// board with no other filter and, for done and cancelled, with the old ones on it: the search shows those too.
func hiddenSearchURL(f store.Filter, away []*store.Task) string {
	keys := make([]string, len(away))
	var statuses []string
	closed := false
	for i, t := range away {
		keys[i] = t.Handle()
		closed = closed || t.Category == "done" || t.Category == "cancelled"
		if s := strconv.Quote(t.Status); !slices.Contains(statuses, s) {
			statuses = append(statuses, s)
		}
	}
	query := "key in (" + strings.Join(keys, ", ") + ")"
	if len(query) > jql.JqlMaxLen {
		if narrowed(f) || (closed && !f.IncludeArchived) {
			return ""
		}
		terms := []string{"project = " + strconv.Quote(f.Project), "status in (" + strings.Join(statuses, ", ") + ")"}
		if id, err := strconv.ParseInt(f.Sprint, 10, 64); err == nil {
			terms = append(terms, "sprint = "+strconv.FormatInt(id, 10))
		} else if strings.EqualFold(f.Sprint, "active") {
			terms = append(terms, "sprint in openSprints()")
		} else if strings.EqualFold(f.Sprint, "none") {
			terms = append(terms, "sprint is empty")
		}
		query = strings.Join(terms, " AND ")
	}
	v := url.Values{"jql": {query}}
	if len(away) > 0 && away[0].ProjectArchived {
		v.Set("archived_projects", "1")
	}
	return "/search?" + v.Encode()
}
