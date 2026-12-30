package web

import (
	"strings"
	"testing"
)

func TestWaitingFilterAndQuietColumns(t *testing.T) {
	_, srv := checklistBoard(t)
	keys := statusByCategory(t, srv, "alpha")
	newIssue(t, srv, map[string]any{"title": "Waits", "project": "alpha", "status": keys["waiting"]})
	newIssue(t, srv, map[string]any{"title": "Works", "project": "alpha", "status": keys["active"]})

	page := qfGet(t, srv, "/?project=alpha&sprint=&qf=waiting")
	if !strings.Contains(page, "Waits") || strings.Contains(page, "Works") {
		t.Errorf("waiting filter: %v", qfCards(page))
	}
	if !strings.Contains(page, "minmax(112px, 480px)") {
		t.Error("a sole open column takes the whole width")
	}
	// the strip says what its header says
	i := strings.Index(page, `class="vt" data-collapse="`+keys["active"]+`"`)
	if i < 0 || !strings.Contains(page[i:i+300], "Expand the column · 0") {
		t.Errorf("strip of %s: %.300s", keys["active"], page[max(i, 0):])
	}

	page = string(call(t, srv, "GET", "/?project=alpha&sprint=&jql=nonsense+%3D", nil, 400))
	if strings.Contains(page, `yt-filters" open`) || !strings.Contains(page, `jql-problem-jql`) {
		t.Error("a broken search opens the filters")
	}
}
