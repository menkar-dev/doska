package issue

import (
	"slices"
	"testing"
)

func TestResolveScreenFourLevels(t *testing.T) {
	custom := []FieldDef{{Key: "cf_env", Name: "Env", Type: TypeText}, {Key: "cf_old", Archived: true}}
	rows := []ScreenRow{
		{Field: "value", OnView: true, OnCreate: false},
		{Type: "bug", Field: "value", OnView: true, OnCreate: true},
		{Project: "alpha", Field: "value", OnView: false, OnCreate: true},
		{Project: "alpha", Type: "bug", Field: "value", OnView: true, OnCreate: true, Required: true, Pos: 5},
	}
	for _, c := range []struct {
		project, typ           string
		view, create, required bool
		source                 string
	}{
		{"alpha", "bug", true, true, true, "project+type"},
		{"alpha", "task", false, true, false, "project"},
		{"beta", "bug", true, true, false, "type"},
		{"beta", "task", true, false, false, "default"},
	} {
		s := ResolveScreen(rows, custom, c.project, c.typ)
		f := s[slices.IndexFunc(s, func(f ScreenField) bool { return f.Key == "value" })]
		if f.OnView != c.view || f.OnCreate != c.create || f.Required != c.required || f.Source != c.source {
			t.Errorf("%s/%s: %+v", c.project, c.typ, f)
		}
		if (s[0].Key == "value") != (c.source == "project+type") {
			t.Errorf("%s/%s: first is %s", c.project, c.typ, s[0].Key)
		}
	}
}

func TestBuiltinScreen(t *testing.T) {
	s := ResolveScreen(nil, []FieldDef{{Key: "cf_env", Name: "Env", Type: TypeText}, {Key: "cf_old", Archived: true}}, "alpha", "task")
	keys := s.Shown()
	if keys[len(keys)-2] != "cf_env" || keys[len(keys)-1] != "watchers" || slices.Contains(keys, "cf_old") {
		t.Fatal(keys)
	}
	f := s[len(s)-2]
	if f.OnCreate || !f.OnView || f.Required {
		t.Errorf("a custom field by default: %+v", f)
	}
	// a locked field keeps its place only
	rows := []ScreenRow{{Field: "status", Pos: 1}}
	got := ResolveScreen(rows, nil, "", "task")[0]
	if got.Key != "status" || !got.OnView || !got.OnCreate || !got.Required {
		t.Errorf("%+v", got)
	}
}
