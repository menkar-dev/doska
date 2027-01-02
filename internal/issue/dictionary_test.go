package issue

import (
	"errors"
	"slices"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func TestDictionaryValues(t *testing.T) {
	str := func(s string) *string { return &s }
	what := i18n.Key("err.w.label_name")
	name, color, pos := "Old", "#112233", 7
	if err := errors.Join(setName(&name, nil, what, 5), setColor(&color, nil), setPos(&pos, nil)); err != nil || name != "Old" || color != "#112233" || pos != 7 {
		t.Errorf("nil changed a value: %q %q %d %v", name, color, pos, err)
	}
	if err := errors.Join(setName(&name, str(" New "), what, 5), setColor(&color, str(" #AABBCC ")), setPos(&pos, ptr(0))); err != nil || name != "New" || color != "#aabbcc" || pos != 0 {
		t.Errorf("values: %q %q %d %v", name, color, pos, err)
	}
	if err := setColor(&color, str("")); err != nil || color != "" {
		t.Errorf("an empty colour clears: %q %v", color, err)
	}
	wantCode(t, setName(&name, str(" "), what, 5), "err.wf.empty_name")
	wantCode(t, setName(&name, str("longer"), what, 5), "err.wf.name_long")
	wantCode(t, setColor(&color, str("red")), "err.project.color")
	wantCode(t, setPos(&pos, ptr(-1)), "err.field.pos")
	wantCode(t, setPos(&pos, ptr(1_000_001)), "err.field.pos")
}

func TestNameOwner(t *testing.T) {
	names := map[string]string{"ui": "Интерфейс ", "web": "Web"}
	for _, c := range []struct{ key, name, want string }{
		{"new", "ИНТЕРФЕЙС", "ui"},
		{"web", " интерфейс", "ui"},
		{"ui", "интерфейс", ""},
		{"new", "ui", ""},
		{"new", "API", ""},
	} {
		if got := nameOwner(names, c.key, c.name); got != c.want {
			t.Errorf("%q for %s: %q, want %q", c.name, c.key, got, c.want)
		}
	}
}

func TestReorder(t *testing.T) {
	rows := []string{"a", "b", "c"}
	self := func(s string) string { return s }
	for _, c := range []struct{ keys, want []string }{
		{nil, []string{"a", "b", "c"}},
		{[]string{"c"}, []string{"c", "a", "b"}},
		{[]string{"b", "c", "a"}, []string{"b", "c", "a"}},
	} {
		if got, err := reorder(rows, self, c.keys, fieldNotFound); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%v: %v %v", c.keys, got, err)
		}
	}
	for _, keys := range [][]string{{"a", "x"}, {"b", "b"}} {
		_, err := reorder(rows, self, keys, fieldNotFound)
		wantCode(t, err, "err.nf.field")
	}
	if !slices.Equal(rows, []string{"a", "b", "c"}) {
		t.Errorf("the rows of the caller changed: %v", rows)
	}
}

func TestArchiveEvent(t *testing.T) {
	for _, c := range []struct {
		was, now bool
		want     string
	}{{false, true, "archived"}, {true, false, "restored"}, {false, false, "changed"}, {true, true, "changed"}} {
		if got := archiveEvent(c.was, c.now, Ev("archived"), Ev("restored"), Ev("changed")); got.Key != c.want {
			t.Errorf("%v to %v: %s", c.was, c.now, got.Key)
		}
	}
}

// The key of one field and the name of another: the refusal always names the key.
func TestFieldNameTakenKeyFirst(t *testing.T) {
	names := map[string]string{"cf_a": "cf_b", "cf_b": "Size", "cf_c": "Other"}
	for range 50 {
		if got := fieldNameTaken(names, "cf_c", "CF_B"); got != "cf_b" {
			t.Fatalf("got %q, want cf_b", got)
		}
	}
}
