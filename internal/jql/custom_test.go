package jql

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

type sample struct {
	id    int64
	text  *string
	num   *float64
	date  *string
	who   *string
	link  *string
	sel   *int // place of the option
	multi []int
}

var options = []string{"Zeta", "Alpha", "Mid one"}

func customStore(t *testing.T) (*store.Store, []sample) {
	t.Helper()
	s := store.NewTestStore(t)
	ctx := context.Background()
	for _, f := range []struct{ typ, name string }{{"text", "Note"}, {"number", "Cost"}, {"date", "Ship on"}, {"user", "Checker"}, {"select", "Stage"}, {"multiselect", "Where"}, {"link", "Page"}, {"text", "Old"}} {
		in := issue.FieldInput{Type: f.typ, Name: store.Ptr(f.name), Author: "test"}
		if f.typ == "select" || f.typ == "multiselect" {
			var opts []issue.FieldOptionInput
			for _, o := range options {
				opts = append(opts, issue.FieldOptionInput{Name: o})
			}
			in.Options = &opts
		}
		if _, err := issue.CreateField(ctx, s.AdminRepo(), in, Reserved); err != nil {
			t.Fatal(err)
		}
	}
	defs, err := store.CustomFieldDefs(ctx, s.DB)
	store.Must(t, err)
	ids := map[string][]string{}
	for _, d := range defs {
		for _, o := range d.Config.Options {
			ids[d.Key] = append(ids[d.Key], o.ID)
		}
	}
	r := rand.New(rand.NewSource(1))
	pick := func() bool { return r.Intn(4) > 0 }
	var out []sample
	for i := 0; i < 60; i++ {
		x := sample{id: store.Mk(t, s, "t"+strconv.Itoa(i))}
		v := map[string]any{}
		if pick() {
			x.text = store.Ptr([]string{"Red fox", "blue", "Red", "100% sure_"}[r.Intn(4)])
			v["cf_note"] = *x.text
		}
		if pick() {
			n := []float64{-2.5, 0, 1, 2, 10, 100}[r.Intn(6)]
			x.num = &n
			v["cf_cost"] = *x.num
		}
		if pick() {
			x.date = store.Ptr(fmt.Sprintf("2026-%02d-%02d", 1+r.Intn(12), 1+r.Intn(3)))
			v["cf_ship_on"] = *x.date
		}
		if pick() {
			x.who = store.Ptr(store.Owner())
			v["cf_checker"] = *x.who
		}
		if pick() {
			x.link = store.Ptr([]string{"https://a.example/x", "https://b.example/y"}[r.Intn(2)])
			v["cf_page"] = *x.link
		}
		if pick() {
			x.sel = store.PtrInt(r.Intn(3))
			v["cf_stage"] = ids["cf_stage"][*x.sel]
		}
		for j := range options {
			if r.Intn(3) == 0 {
				x.multi = append(x.multi, j)
			}
		}
		if len(x.multi) > 0 {
			var l []string
			for _, j := range x.multi {
				l = append(l, ids["cf_where"][j])
			}
			v["cf_where"] = l
		}
		if len(v) > 0 {
			values := map[string]json.RawMessage{}
			for k, val := range v {
				b, err := json.Marshal(val)
				store.Must(t, err)
				values[k] = b
			}
			_, err := s.Update(ctx, x.id, store.Patch{Values: values, Author: "test"})
			store.Must(t, err)
		}
		out = append(out, x)
	}
	return s, out
}

func has[T comparable](p *T, want ...T) bool { return p != nil && slices.Contains(want, *p) }

func TestPgJQLCustomFieldsAgainstBruteForce(t *testing.T) {
	s, all := customStore(t)
	owner := store.Owner()
	filters := []struct {
		q    string
		want func(x sample) bool
	}{
		{`cf_note = "Red"`, func(x sample) bool { return has(x.text, "Red") }},
		{`Note != Red`, func(x sample) bool { return !has(x.text, "Red") }},
		{`note ~ red`, func(x sample) bool { return x.text != nil && strings.Contains(strings.ToLower(*x.text), "red") }},
		{`Note ~ "% sure_"`, func(x sample) bool { return has(x.text, "100% sure_") }},
		{`Note !~ red`, func(x sample) bool { return x.text == nil || !strings.Contains(strings.ToLower(*x.text), "red") }},
		{`Note in (blue, "Red fox")`, func(x sample) bool { return has(x.text, "blue", "Red fox") }},
		{`Note is empty`, func(x sample) bool { return x.text == nil }},
		{`Note is not empty`, func(x sample) bool { return x.text != nil }},
		{`Cost = 2.0`, func(x sample) bool { return has(x.num, 2) }},
		{`Cost != 2`, func(x sample) bool { return !has(x.num, 2) }},
		{`Cost in (0, -2.5)`, func(x sample) bool { return has(x.num, 0, -2.5) }},
		{`Cost not in (0, -2.5)`, func(x sample) bool { return !has(x.num, 0, -2.5) }},
		{`Cost > 1`, func(x sample) bool { return x.num != nil && *x.num > 1 }},
		{`Cost <= 1`, func(x sample) bool { return x.num != nil && *x.num <= 1 }},
		{`not Cost > 1`, func(x sample) bool { return x.num == nil || *x.num <= 1 }},
		{`Cost is empty`, func(x sample) bool { return x.num == nil }},
		{`"Ship on" >= 2026-06-02`, func(x sample) bool { return x.date != nil && *x.date >= "2026-06-02" }},
		{`"ship on" < 2026-06-02`, func(x sample) bool { return x.date != nil && *x.date < "2026-06-02" }},
		{`cf_ship_on = 2026-03-01`, func(x sample) bool { return has(x.date, "2026-03-01") }},
		{`cf_ship_on in (2026-03-01, 2026-04-02)`, func(x sample) bool { return has(x.date, "2026-03-01", "2026-04-02") }},
		{`cf_ship_on is empty`, func(x sample) bool { return x.date == nil }},
		{`Checker = me`, func(x sample) bool { return has(x.who, owner) }},
		{`Checker in (currentUser())`, func(x sample) bool { return has(x.who, owner) }},
		{`Checker != nobody`, func(x sample) bool { return true }},
		{`Checker is empty`, func(x sample) bool { return x.who == nil }},
		{`Page = "https://a.example/x"`, func(x sample) bool { return has(x.link, "https://a.example/x") }},
		{`Page ~ b.example`, func(x sample) bool { return has(x.link, "https://b.example/y") }},
		{`Page is empty`, func(x sample) bool { return x.link == nil }},
		{`Stage = alpha`, func(x sample) bool { return has(x.sel, 1) }},
		{`Stage in (Zeta, "Mid one")`, func(x sample) bool { return has(x.sel, 0, 2) }},
		{`Stage != Zeta`, func(x sample) bool { return !has(x.sel, 0) }},
		{`Stage is empty`, func(x sample) bool { return x.sel == nil }},
		{`Where = Alpha`, func(x sample) bool { return slices.Contains(x.multi, 1) }},
		{`Where in (Alpha, Zeta)`, func(x sample) bool { return slices.Contains(x.multi, 0) || slices.Contains(x.multi, 1) }},
		{`Where not in (Alpha, Zeta)`, func(x sample) bool { return !slices.Contains(x.multi, 0) && !slices.Contains(x.multi, 1) }},
		{`Where is empty`, func(x sample) bool { return len(x.multi) == 0 }},
		{`Stage = Alpha or Cost > 5 and Note is empty`, func(x sample) bool { return has(x.sel, 1) || x.num != nil && *x.num > 5 && x.text == nil }},
	}
	for _, f := range filters {
		var want []int64
		for _, x := range all {
			if f.want(x) {
				want = append(want, x.id)
			}
		}
		got := searchIDs(t, s, f.q)
		slices.Sort(got)
		if !slices.Equal(got, want) && !(len(got) == 0 && len(want) == 0) {
			t.Errorf("%s: got %v, want %v", f.q, got, want)
		}
	}

	// empty last in both directions, equal values by id
	type key struct {
		s   string
		n   float64
		set bool
	}
	str := func(p *string) key {
		if p == nil {
			return key{}
		}
		return key{s: *p, set: true}
	}
	place := func(p *int) key {
		if p == nil {
			return key{}
		}
		return key{n: float64(*p), set: true}
	}
	orders := map[string]func(x sample) key{
		"cf_note": func(x sample) key { return str(x.text) },
		"Cost": func(x sample) key {
			if x.num == nil {
				return key{}
			}
			return key{n: *x.num, set: true}
		},
		`"Ship on"`: func(x sample) key { return str(x.date) },
		"Checker":   func(x sample) key { return str(x.who) },
		"Page":      func(x sample) key { return str(x.link) },
		"Stage":     func(x sample) key { return place(x.sel) },
		"Where": func(x sample) key {
			if len(x.multi) == 0 {
				return key{}
			}
			return key{n: float64(x.multi[0]), set: true}
		},
	}
	for name, of := range orders {
		for _, desc := range []bool{false, true} {
			sorted := slices.Clone(all)
			slices.SortStableFunc(sorted, func(a, b sample) int {
				x, y := of(a), of(b)
				switch {
				case x.set != y.set:
					if x.set {
						return -1
					}
					return 1
				}
				c := strings.Compare(x.s, y.s)
				if x.n != y.n {
					c = 1
					if x.n < y.n {
						c = -1
					}
				}
				if desc {
					c = -c
				}
				return c
			})
			q := "ORDER BY " + name
			if desc {
				q += " DESC"
			}
			var want []int64
			for _, x := range sorted {
				want = append(want, x.id)
			}
			if got := searchIDs(t, s, q); !slices.Equal(got, want) {
				t.Errorf("%s: got %v, want %v", q, got, want)
			}
		}
	}
}

func TestPgJQLCustomFieldNames(t *testing.T) {
	s, all := customStore(t)
	ctx := context.Background()
	for _, bad := range []string{`Stage = nope`, `Stage > Alpha`, `Stage ~ Al`, `Cost = x`, `Cost ~ 1`, `Note > a`, `Checker = agents()`, `cf_missing = 1`, "Note = \"a\x00\""} {
		if _, err := s.Search(ctx, store.SearchInput{JQL: bad}); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	stored, err := s.FilterRepo().StoreJQL(ctx, `"Ship on" is not empty and STAGE = Alpha ORDER BY cost`)
	store.Must(t, err)
	if want := `cf_ship_on is not empty and cf_stage = #opt:alpha ORDER BY cf_cost`; stored != want {
		t.Fatalf("stored %q, want %q", stored, want)
	}
	before := searchIDs(t, s, stored)
	store.Must(t, issue.UpdateField(ctx, s.AdminRepo(), "cf_stage", issue.FieldInput{Name: store.Ptr("Phase"), Author: "test"}, Reserved))
	if got := searchIDs(t, s, stored); !slices.Equal(got, before) {
		t.Errorf("after the rename: %v, was %v", got, before)
	}
	yes := true
	store.Must(t, issue.UpdateField(ctx, s.AdminRepo(), "cf_note", issue.FieldInput{Archived: &yes, Author: "test"}, Reserved))
	for _, q := range []string{`cf_note is empty`, `Note is empty`, `ORDER BY Note`} {
		if _, err := s.Search(ctx, store.SearchInput{JQL: q}); err == nil {
			t.Errorf("an archived field is known: %q", q)
		}
	}
	g := NewSuggester(s.SuggestRepo(), nil)
	texts := func(q string) []string {
		res, err := g.JQLSuggest(ctx, q, -1)
		store.Must(t, err)
		var out []string
		for _, it := range res.Items {
			out = append(out, it.Text)
		}
		return out
	}
	if got := texts("Ph"); !slices.Contains(got, "Phase") {
		t.Errorf("fields: %v", got)
	}
	if got := texts("cf_"); slices.Contains(got, "Note") || !slices.Contains(got, "Cost") {
		t.Errorf("fields by key: %v", got)
	}
	if got := texts("Phase = "); !slices.Equal(got, options) {
		t.Errorf("options: %v", got)
	}
	if got := texts("Cost "); !slices.Contains(got, ">=") || slices.Contains(got, "~") {
		t.Errorf("operators: %v", got)
	}

	id := all[0].id
	pc, err := g.ParseCommand(ctx, `Phase mid one cf_cost 7 Where Alpha,Zeta Checker me "Ship on" none priority P1`, "")
	store.Must(t, err)
	want := map[string]string{"cf_stage": "", "cf_cost": `"7"`, "cf_where": "", "cf_checker": `"` + store.Owner() + `"`, "cf_ship_on": `""`}
	for k, v := range want {
		if raw, ok := pc.In.Fields[k]; !ok || v != "" && string(raw) != v {
			t.Errorf("%s = %s, want %s", k, raw, v)
		}
	}
	in := pc.In
	in.IDs = []int64{id}
	_, err = s.BulkEdit(ctx, in)
	store.Must(t, err)
	if got := searchIDs(t, s, `cf_cost = 7 and Where = Zeta and Phase = "Mid one" and cf_ship_on is empty and key = `+strconv.FormatInt(id, 10)); len(got) != 1 {
		t.Errorf("after the command: %v", got)
	}
	// an option is kept like a status: by id, shown by its current name
	chosen, err := s.FilterRepo().StoreJQL(ctx, `Phase = "Mid one" or Where in (Alpha, "Mid one")`)
	store.Must(t, err)
	if strings.Contains(chosen, "Mid") || strings.Contains(chosen, "Alpha") {
		t.Fatalf("stored %q", chosen)
	}
	before = searchIDs(t, s, chosen)
	defs, err := store.CustomFieldDefs(ctx, s.DB)
	store.Must(t, err)
	for _, d := range defs {
		if d.Key != "cf_stage" && d.Key != "cf_where" {
			continue
		}
		var opts []issue.FieldOptionInput
		for _, o := range d.Config.Options {
			opts = append(opts, issue.FieldOptionInput{ID: o.ID, Name: o.Name + " 2"})
		}
		store.Must(t, issue.UpdateField(ctx, s.AdminRepo(), d.Key, issue.FieldInput{Options: &opts, Author: "test"}, Reserved))
	}
	if got := searchIDs(t, s, chosen); !slices.Equal(got, before) {
		t.Errorf("after the option rename: %v, was %v", got, before)
	}
	if got, want := s.FilterRepo().ShowJQL(ctx, chosen), `cf_stage = "Mid one 2" or cf_where in ("Alpha 2", "Mid one 2")`; got != want {
		t.Errorf("shown %q, want %q", got, want)
	}
	for _, q := range []string{`Note = now()`, `Page ~ currentUser()`} {
		if _, err := s.Search(ctx, store.SearchInput{JQL: q}); err == nil {
			t.Errorf("%q passed", q)
		}
	}
	if _, err := s.Search(ctx, store.SearchInput{JQL: `Note = a`}); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Errorf("an archived field: %v", err)
	}
	// a field named like a system word of commands is offered by its key
	_, err = issue.CreateField(ctx, s.AdminRepo(), issue.FieldInput{Type: "text", Name: store.Ptr("State"), Author: "test"}, Reserved)
	store.Must(t, err)
	res, err := g.CommandSuggest(ctx, "", -1)
	store.Must(t, err)
	if !slices.ContainsFunc(res.Items, func(it SuggestItem) bool {
		return it.Text == "State" && it.Insert == "cf_state " && it.Hint == "cf_state"
	}) {
		t.Errorf("the command words: %+v", res.Items)
	}
}
