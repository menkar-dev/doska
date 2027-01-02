package issue

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The three dictionaries in memory; log is their settings journal.
type dictTx struct {
	AdminTx
	labels memLabels
	fields memFields
	types  memTypes
	log    []string
}

func (d *dictTx) LabelTx() LabelTx { return &d.labels }
func (d *dictTx) FieldTx() FieldTx { return &d.fields }
func (d *dictTx) TypeTx() TypeTx   { return &d.types }
func (d *dictTx) Audit(_ context.Context, author, subject string, e i18n.M) error {
	d.log = append(d.log, author+" "+subject+" "+e.Key)
	return nil
}

type dictRepo struct {
	AdminRepo
	tx *dictTx
}

func (r dictRepo) Write(_ context.Context, fn func(AdminTx) error) error { return fn(r.tx) }

type memLabels struct {
	LabelTx
	rows []Label
}

func (m *memLabels) index(key string) int {
	return slices.IndexFunc(m.rows, func(l Label) bool { return l.Key == key })
}

func (m *memLabels) LabelNames(context.Context) ([]Label, error) { return m.rows, nil }

func (m *memLabels) Label(_ context.Context, key string) (*Label, bool, error) {
	i := m.index(key)
	if i < 0 {
		return nil, false, nil
	}
	l := m.rows[i]
	return &l, true, nil
}

func (m *memLabels) InsertLabel(_ context.Context, key, name, color, desc string) error {
	m.rows = append(m.rows, Label{Key: key, Name: name, Color: color, Description: desc})
	return nil
}

func (m *memLabels) SaveLabel(_ context.Context, key, name, color, desc string) error {
	m.rows[m.index(key)] = Label{Key: key, Name: name, Color: color, Description: desc}
	return nil
}

type memFields struct {
	FieldTx
	rows    []FieldDef
	indexed []string
}

func (m *memFields) CustomFields(context.Context) ([]FieldDef, error) {
	return slices.SortedStableFunc(slices.Values(m.rows), func(a, b FieldDef) int { return a.Pos - b.Pos }), nil
}

func (m *memFields) FieldNames(context.Context) (map[string]string, error) {
	out := map[string]string{}
	for _, d := range m.rows {
		out[d.Key] = d.Name
	}
	return out, nil
}

func (m *memFields) SaveField(_ context.Context, d FieldDef) error {
	m.rows[slices.IndexFunc(m.rows, func(o FieldDef) bool { return o.Key == d.Key })] = d
	return nil
}

func (m *memFields) ReindexField(_ context.Context, key string) error {
	m.indexed = append(m.indexed, key)
	return nil
}

type memTypes struct {
	TypeTx
	rows Types
	pos  []int
}

func (m *memTypes) Types(context.Context) (Types, error)              { return slices.Clone(m.rows), nil }
func (m *memTypes) TypeUse(context.Context, string) (int, int, error) { return 0, 0, nil }
func (m *memTypes) DefaultOf(context.Context, string) (int, error)    { return 0, nil }

func (m *memTypes) InsertType(ctx context.Context, t TaskType, pos int) error {
	return m.SaveType(ctx, t, pos)
}

// The row goes last, so an order written in full can be read back.
func (m *memTypes) SaveType(_ context.Context, t TaskType, pos int) error {
	m.rows = append(slices.DeleteFunc(m.rows, func(o TaskType) bool { return o.Key == t.Key }), t)
	m.pos = append(m.pos, pos)
	return nil
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var c interface{ Code() string }
	got := ""
	if errors.As(err, &c) {
		got = c.Code()
	}
	if got != code || (err == nil) != (code == "") {
		t.Errorf("want %q, got %v", code, err)
	}
}

func (d *dictTx) wantLog(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(d.log, want) {
		t.Errorf("journal:\n%s\nwant:\n%s", strings.Join(d.log, "\n"), strings.Join(want, "\n"))
	}
	d.log = nil
}

func TestLabelWrites(t *testing.T) {
	ctx, s := context.Background(), func(v string) *string { return &v }
	tx := &dictTx{labels: memLabels{rows: []Label{{Key: "ui", Name: "Interface", Color: "#112233"}, {Key: "web", Name: "web"}}}}
	r := dictRepo{tx: tx}
	create := func(key string, in LabelInput) error {
		in.Key, in.Author = key, "ann"
		_, err := CreateLabel(ctx, r, in)
		return err
	}
	update := func(key string, in LabelInput) error {
		in.Author = "ann"
		return UpdateLabel(ctx, r, key, in)
	}

	wantCode(t, create("x", LabelInput{Name: s(strings.Repeat("x", 61)), Color: s("red")}), "err.wf.name_long")
	wantCode(t, create("ui", LabelInput{Name: s("web"), Color: s("red")}), "err.project.color")
	wantCode(t, create("ui", LabelInput{Name: s("web")}), "err.conflict.label_exists")
	wantCode(t, create("x", LabelInput{Name: s(" INTERFACE")}), "err.conflict.label_name_exists")
	wantCode(t, update("none", LabelInput{Name: s("")}), "err.nf.label")
	wantCode(t, update("web", LabelInput{Name: s("interface"), Color: s("red")}), "err.conflict.label_name_exists")
	wantCode(t, update("web", LabelInput{Name: s(" "), Color: s("red")}), "err.wf.empty_name")
	wantCode(t, update("web", LabelInput{Name: s("web"), Color: s("")}), "")
	tx.wantLog(t)

	// The name of a label may be the key of another one; a blank name is the key.
	wantCode(t, create("x", LabelInput{Name: s("ui")}), "")
	wantCode(t, create("y", LabelInput{Name: s(" "), Color: s("#AABBCC")}), "")
	wantCode(t, update("ui", LabelInput{Name: s("interface"), Color: s("")}), "")
	tx.wantLog(t, "ann label:x au.label_created", "ann label:y au.label_created", "ann label:ui au.label_changed")
	want := []Label{{Key: "ui", Name: "interface"}, {Key: "web", Name: "web"}, {Key: "x", Name: "ui"}, {Key: "y", Name: "y", Color: "#aabbcc"}}
	if !slices.Equal(tx.labels.rows, want) {
		t.Errorf("%+v", tx.labels.rows)
	}
}

func TestFieldWrites(t *testing.T) {
	ctx, s := context.Background(), func(v string) *string { return &v }
	yes, no, far := true, false, 1_000_001
	tx := &dictTx{fields: memFields{rows: []FieldDef{
		{Key: "cf_a", Name: "A", Type: TypeText, Pos: 1}, {Key: "cf_b", Name: "B", Type: TypeNumber, Pos: 2},
		{Key: "cf_old", Name: "Old", Type: TypeText, Pos: 3, Archived: true}, {Key: "cf_c", Name: "C", Type: TypeText, Pos: 4}}}}
	r := dictRepo{tx: tx}
	update := func(key string, in FieldInput) error {
		in.Author = "ann"
		return UpdateField(ctx, r, key, in, func(string) bool { return false })
	}

	wantCode(t, update("cf_none", FieldInput{Name: s("")}), "err.nf.field")
	wantCode(t, update("cf_a", FieldInput{Name: s(""), Pos: &far}), "err.wf.empty_name")
	wantCode(t, update("cf_a", FieldInput{Name: s("b"), Pos: &far}), "err.field.pos")
	wantCode(t, update("cf_a", FieldInput{Name: s("b")}), "err.conflict.field_name_exists")
	wantCode(t, update("cf_a", FieldInput{Name: s("CF_B")}), "err.conflict.field_name_exists")
	wantCode(t, update("cf_a", FieldInput{Name: s("old")}), "err.conflict.field_name_archived")
	wantCode(t, update("cf_a", FieldInput{Name: s("A"), Archived: &no}), "")
	tx.wantLog(t)

	wantCode(t, update("cf_a", FieldInput{Archived: &yes}), "")
	wantCode(t, update("cf_a", FieldInput{Archived: &yes, Name: s("AA")}), "")
	wantCode(t, update("cf_a", FieldInput{Archived: &no}), "")
	wantCode(t, update("cf_b", FieldInput{Archived: &yes}), "")
	wantCode(t, update("cf_b", FieldInput{Archived: &no}), "")
	tx.wantLog(t, "ann field:cf_a au.field_archived", "ann field:cf_a au.field_changed", "ann field:cf_a au.field_restored",
		"ann field:cf_b au.field_archived", "ann field:cf_b au.field_restored")
	if !slices.Equal(tx.fields.indexed, []string{"cf_a", "cf_a"}) {
		t.Errorf("reindexed: %v", tx.fields.indexed)
	}

	for _, keys := range [][]string{{"cf_b", "cf_none"}, {"cf_b", "cf_b"}, {"cf_old"}} {
		wantCode(t, OrderFields(ctx, r, keys, "ann"), "err.nf.field")
	}
	tx.wantLog(t)
	wantCode(t, OrderFields(ctx, r, []string{"cf_c", "cf_b"}, "ann"), "")
	wantCode(t, OrderFields(ctx, r, []string{"cf_c"}, "ann"), "")
	tx.wantLog(t, "ann field au.fields_ordered")
	pos := map[string]int{}
	for _, d := range tx.fields.rows {
		pos[d.Key] = d.Pos
	}
	if pos["cf_c"] != 1 || pos["cf_b"] != 2 || pos["cf_a"] != 3 || pos["cf_old"] != 3 {
		t.Errorf("order: %v", pos)
	}
}

func TestTypeWrites(t *testing.T) {
	ctx, s := context.Background(), func(v string) *string { return &v }
	yes, no, far, five, top, bad := true, false, -1, 5, LevelTop, 9
	tx := &dictTx{types: memTypes{rows: slices.Clone(StandardTypes)}}
	r := dictRepo{tx: tx}
	create := func(in TypeInput) error {
		in.Author = "ann"
		_, err := CreateType(ctx, r, in)
		return err
	}
	update := func(key string, in TypeInput) error {
		in.Author = "ann"
		return UpdateType(ctx, r, key, in)
	}

	wantCode(t, update("none", TypeInput{Name: s("")}), "err.type.not_found")
	wantCode(t, DeleteType(ctx, r, "none", "ann"), "err.type.not_found")
	wantCode(t, update("bug", TypeInput{Name: s(""), Color: s("red")}), "err.wf.empty_name")
	wantCode(t, update("bug", TypeInput{Color: s("red"), Level: &bad}), "err.project.color")
	wantCode(t, update("bug", TypeInput{Level: &bad, Pos: &far}), "err.type.level")
	wantCode(t, update("bug", TypeInput{Pos: &far, Aliases: &[]string{strings.Repeat("x", 41)}}), "err.field.pos")
	wantCode(t, update("bug", TypeInput{Name: s("Story")}), "err.conflict.type_word")
	wantCode(t, create(TypeInput{Name: s("Flaw"), Aliases: &[]string{"баг"}}), "err.conflict.type_word")
	tx.wantLog(t)

	wantCode(t, create(TypeInput{Name: s("Spike"), Pos: &five}), "")
	wantCode(t, create(TypeInput{Name: s("Probe"), Archived: &yes}), "")
	wantCode(t, update("bug", TypeInput{Archived: &yes}), "")
	wantCode(t, update("bug", TypeInput{Color: s("#AABBCC"), Pos: &five}), "")
	wantCode(t, update("bug", TypeInput{Archived: &no}), "")
	wantCode(t, update("bug", TypeInput{Archived: &yes, Level: &top}), "")
	tx.wantLog(t, "ann type:spike au.type_created", "ann type:probe au.type_created", "ann type:bug au.type_archived",
		"ann type:bug au.type_changed", "ann type:bug au.type_restored", "ann type:bug au.type_level")
	if !slices.Equal(tx.types.pos, []int{5, -1, -1, 5, -1, -1}) {
		t.Errorf("places: %v", tx.types.pos)
	}

	tx.types.rows = slices.Clone(StandardTypes)
	wantCode(t, OrderTypes(ctx, r, []string{"bug", "none"}, "ann"), "err.type.not_found")
	wantCode(t, OrderTypes(ctx, r, []string{"task", "bug"}, "ann"), "")
	tx.wantLog(t)
	// A repeated key counts once.
	wantCode(t, OrderTypes(ctx, r, []string{"epic", "bug", "epic"}, "ann"), "")
	tx.wantLog(t, "ann type au.types_ordered")
	if got := tx.types.rows.Keys(); !slices.Equal(got, []string{"epic", "bug", "task", "story", "subtask"}) {
		t.Errorf("order: %v", got)
	}
}
