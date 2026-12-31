package issue

import (
	"context"
	"slices"
	"testing"
)

func TestFieldOfChosenProjects(t *testing.T) {
	custom := []FieldDef{
		{Key: "cf_env", Type: TypeText, Config: FieldConfig{Limited: true, Projects: []string{"alpha"}}},
		{Key: "cf_note", Type: TypeText},
		{Key: "cf_orphan", Type: TypeText, Config: FieldConfig{Limited: true}},
	}
	rows := []ScreenRow{{Field: "cf_env", OnView: true, OnCreate: true, Required: true}}
	for project, want := range map[string][]string{"alpha": {"cf_env", "cf_note"}, "beta": {"cf_note"}} {
		var got []string
		for _, f := range ResolveScreen(rows, custom, project, "task") {
			if f.Name != "" || f.Type != "" {
				got = append(got, f.Key)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v", project, got)
		}
	}
	for _, d := range custom {
		if off := FieldOff(rows, d, "beta", "task"); off != d.Config.Limited {
			t.Errorf("%s in beta: off %v", d.Key, off)
		}
	}
	if FieldOff(rows, custom[0], "alpha", "task") {
		t.Error("off in its own project")
	}

	member := WithPrincipal(context.Background(), &Principal{Rights: &Rights{projects: []string{"alpha", "beta"}}})
	if custom[0].VisibleTo(member) || custom[2].VisibleTo(member) || !custom[1].VisibleTo(member) {
		t.Error("a reader of none of the projects")
	}
	admin := WithPrincipal(context.Background(), &Principal{Admin: true})
	if !custom[0].VisibleTo(admin) || !custom[2].VisibleTo(admin) || !custom[2].VisibleTo(context.Background()) {
		t.Error("an administrator sees every field")
	}
}
