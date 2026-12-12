package app

import (
	"os"
	"strings"
	"testing"
)

// Охрана шва: перебор статусов ради входа в спринт и начального статуса
// живёт только в workflow.go.
func TestNoSprintStatusLoopsOutsideWorkflow(t *testing.T) {
	files := goSources()
	if len(files) == 0 {
		t.Fatal("не найдено ни одного .go-файла: скан бесполезен")
	}
	for _, f := range files {
		if f == "../workflow/workflow.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, bad := range []string{`st.Category == "active" && st.Queue`, `FirstOf("backlog")`} {
			if strings.Contains(src, bad) {
				t.Errorf("%s: %s — используйте методы Workflow", f, bad)
			}
		}
	}
}
