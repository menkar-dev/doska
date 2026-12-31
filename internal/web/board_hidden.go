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

// issues of the board's own selection that stand in hidden columns; onBoard are those a column shows all the same
func hiddenOnBoard(tasks []*store.Task, layout []service.ColumnSlot, backlog, cancelled, panel bool, onBoard map[int64]bool) []*store.Task {
	slots := map[string]service.ColumnSlot{}
	for _, s := range layout {
		slots[s.Status.Key] = s
	}
	var away []*store.Task
	for _, t := range tasks {
		s, known := slots[t.Status]
		// the panel does not hold an issue of an open sprint
		inPanel := panel && (t.SprintID == nil || t.SprintState == "closed")
		if known && !onBoard[t.ID] && s.Hidden(backlog, cancelled, inPanel) {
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
