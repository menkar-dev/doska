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

// issues of the board's own selection that stand in hidden columns, and their statuses
func hiddenOnBoard(tasks []*store.Task, layout []service.ColumnSlot, cancelled, panel bool) ([]*store.Task, []string) {
	off := map[string]bool{}
	for _, s := range layout {
		if s.Hidden(cancelled, panel) {
			off[s.Status.Key] = true
		}
	}
	var away []*store.Task
	var statuses []string
	for _, t := range tasks {
		if !off[t.Status] {
			continue
		}
		away = append(away, t)
		if !slices.Contains(statuses, t.Status) {
			statuses = append(statuses, t.Status)
		}
	}
	return away, statuses
}

// A list of keys names exactly these issues, whatever narrowed the board. A list too long for a query gives
// way to the project, sprint and statuses, which may match more.
func hiddenSearchURL(project, sprint string, away []*store.Task, statuses []string) string {
	keys := make([]string, len(away))
	for i, t := range away {
		keys[i] = t.Handle()
	}
	query := "key in (" + strings.Join(keys, ", ") + ")"
	if len(query) > jql.JqlMaxLen {
		terms := []string{"project = " + strconv.Quote(project), "status in (" + strings.Join(statuses, ", ") + ")"}
		if id, err := strconv.ParseInt(sprint, 10, 64); err == nil {
			terms = append(terms, "sprint = "+strconv.FormatInt(id, 10))
		} else if strings.EqualFold(sprint, "active") {
			terms = append(terms, "sprint in openSprints()")
		} else if strings.EqualFold(sprint, "none") {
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
