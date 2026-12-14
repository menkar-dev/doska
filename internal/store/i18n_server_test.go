package store

import (
	"context"
	"github.com/menkar-dev/doska/internal/issue"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// TestFreshSeedAndErrorsAreEnglish — свежая база: процесс и статусы из сида английские,
// отказы API и ошибки хранилища — английские.
func TestFreshSeedAndErrorsAreEnglish(t *testing.T) {
	st, err := OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	wfs, err := issue.Workflows(context.Background(), st.WorkflowRepo())
	if err != nil || len(wfs) == 0 {
		t.Fatalf("процессы: %v %v", wfs, err)
	}
	for _, w := range wfs {
		if i18n.Cyrillic.MatchString(w.Name) {
			t.Errorf("имя процесса из сида: %q", w.Name)
		}
		for _, s := range w.Statuses {
			if i18n.Cyrillic.MatchString(s.Label) {
				t.Errorf("подпись статуса из сида: %q", s.Label)
			}
		}
	}
	// Отказы хранилища.
	_, errs := map[string]error{}, []error{}
	_, e1 := st.Create(ctx, NewTask{Title: "", Project: "infra", Author: "test"})
	_, e2 := st.Create(ctx, NewTask{Title: "x", Project: "nope", Author: "test"})
	_, e3 := st.Get(ctx, 999)
	bad := 4
	_, e4 := st.Create(ctx, NewTask{Title: "x", Project: "infra", Points: &bad, Author: "test"})
	errs = append(errs, e1, e2, e3, e4)
	for i, e := range errs {
		if e == nil || i18n.Cyrillic.MatchString(e.Error()) {
			t.Errorf("ошибка %d: %v", i+1, e)
		}
	}
}
