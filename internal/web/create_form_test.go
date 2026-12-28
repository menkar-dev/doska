package web

import (
	"encoding/json"
	"html"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// Диалог создания по HTTP: автор — вошедший, статусы — только видимых проектов, наблюдателю кнопок нет.
func TestCreateFormPerUserDOSKA308(t *testing.T) {
	w, _ := accessSetup(t)
	page := func(s *sess, path string) string {
		_, out := s.do(t, "GET", path, nil)
		return string(out)
	}
	alice := page(w.a, "/backlog")
	at := strings.Index(alice, "data-create-reporter")
	if at < 0 || !strings.Contains(alice[at:at+400], " alice</span>") {
		t.Error("автор в форме — не вошедший")
	}
	m := regexp.MustCompile(`data-states="([^"]*)"`).FindStringSubmatch(alice)
	if m == nil {
		t.Fatal("нет статусов формы")
	}
	var states map[string]map[string][]createState
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &states); err != nil {
		t.Fatal(err)
	}
	if len(states["doska"]["backlog"]) == 0 || states["tracker"] != nil {
		t.Errorf("статусы формы: %v", states)
	}
	for _, path := range []string{"/backlog", "/", "/sprints", "/roadmap"} {
		if strings.Contains(page(w.b, path), `data-new="issue"`) {
			t.Errorf("%s: наблюдателю показано создание", path)
		}
	}
}

// «Следующий» — первый запланированный мимо демо; без него пункт остаётся, но задача в спринт не встаёт.
func TestCreateSprintsDOSKA308(t *testing.T) {
	got := createSprints([]*service.SprintDTO{
		{ID: 1, Name: "Now", State: "active"}, {ID: 2, Name: "Demo", State: "planned", Demo: true},
		{ID: 3, Name: "Soon", State: "planned"}, {ID: 4, Name: "Later", State: "planned"},
	})
	want := []createSprint{{"current", "Now", 1, true}, {"next", "Soon", 3, true}, {"2", "Demo", 2, true}, {"4", "Later", 4, true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("спринты формы: %+v", got)
	}
	if got := createSprints(nil); !reflect.DeepEqual(got, []createSprint{{Value: "next"}}) {
		t.Errorf("без спринтов: %+v", got)
	}
}
