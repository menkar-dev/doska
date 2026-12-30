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
	// the strip of a column emptied by the filter still says what it holds
	i := strings.Index(page, `class="vt" data-collapse="`+keys["active"]+`"`)
	if i < 0 || !strings.Contains(page[i:i+300], "0 of 1") {
		t.Errorf("strip of %s: %.300s", keys["active"], page[max(i, 0):])
	}

	page = qfGet(t, srv, "/?project=alpha&sprint=&jql=nonsense+%3D")
	if strings.Contains(page, `yt-filters" open`) || !strings.Contains(page, `jql-err`) {
		t.Error("a broken search opens the filters")
	}
}
