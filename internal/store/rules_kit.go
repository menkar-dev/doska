//go:build !prod

package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// RuleItems — пункты, которые тесты кладут в каждую задачу; ключ — короткое имя для tick.
var RuleItems = []struct {
	ID, Text string
	Required bool
}{
	{"tests", "Tests green", true},
	{"docs", "Docs updated", false},
}

// seedRuleItems пишет ruleItems в оба списка задачи прямо в tasks.custom (id =
// короткое имя), отмечая tick.
func seedRuleItems(t *testing.T, st *Store, id int64, tick map[string][]string) {
	ctx := context.Background()
	t.Helper()
	custom := map[string][]ChecklistItemState{}
	for _, f := range []string{FieldDoR, FieldDoD} {
		for _, it := range RuleItems {
			done := false
			for _, x := range tick[f] {
				done = done || x == it.ID
			}
			custom[f] = append(custom[f], ChecklistItemState{ID: it.ID, Text: it.Text, Required: it.Required, Done: done})
		}
	}
	b, _ := json.Marshal(custom)
	if _, err := st.DB.ExecContext(ctx, `UPDATE tasks SET custom = ? WHERE id = ?`, string(b), id); err != nil {
		t.Fatal(err)
	}
}

func RuleStore(t *testing.T) *Store {
	t.Helper()
	st, err := OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, k := range []string{"alpha", "beta"} {
		if _, err := st.CreateProject(context.Background(), ProjectInput{Key: k, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func SetList(t *testing.T, st *Store, project, field, mode string, enabled bool) {
	t.Helper()
	cfg := ChecklistCfg{Enabled: enabled, Mode: mode}
	if _, err := st.SetChecklists(context.Background(), project, map[string]ChecklistCfg{field: cfg}, "test"); err != nil {
		t.Fatal(err)
	}
}

func RuleTask(t *testing.T, st *Store, project, status string, tick map[string][]string) *Task {
	t.Helper()
	ctx := context.Background()
	tk, err := st.Create(ctx, NewTask{Title: "T", Project: project, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	seedRuleItems(t, st, tk.ID, tick)
	if status != "todo" {
		if _, err := st.Update(ctx, tk.ID, Patch{Status: &status, AckWarnings: true, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	return tk
}

func HasEvent(t *testing.T, st *Store, id int64, sub string) bool {
	t.Helper()
	return LogHas(t, st, id, sub)
}
