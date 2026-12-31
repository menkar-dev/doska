package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/textdiff"

	"github.com/menkar-dev/doska/internal/issue"
)

type diffView struct {
	Lines []textdiff.Line
	// Whole: too large to compare, both texts are shown
	Whole    bool
	Old, New string
}

// pageDiff is the fragment the history opens: {entry}/{n} is the n-th change of a journal record or the n-th earlier version of a comment.
func (a *app) pageDiff(w http.ResponseWriter, r *http.Request) {
	id, err := a.svc.Resolve(r.Context(), r.PathValue("key"))
	if err != nil {
		uiErr(w, r, err)
		return
	}
	d, err := a.svc.Tasks().Detail(r.Context(), id)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	entry, _ := strconv.ParseInt(r.PathValue("entry"), 10, 64)
	n, _ := strconv.Atoi(r.PathValue("n"))
	old, now, ok := a.textsOf(r, d, entry, n)
	if !ok {
		uiErr(w, r, i18n.NotFound("err.nf.ref", entry))
		return
	}
	v := diffView{}
	lines, small := textdiff.Lines(old, now)
	if v.Lines = lines; !small {
		v.Whole, v.Old, v.New = true, old, now
	}
	t, err := a.pg(r).task.Clone()
	var buf bytes.Buffer
	if err == nil {
		err = t.ExecuteTemplate(&buf, "diff", v)
	}
	if err != nil {
		uiErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeHTML(w, http.StatusOK, buf.Bytes())
}

// textsOf are the text before a change and the text after it: that before the next change of the same field, or today's one.
func (a *app) textsOf(r *http.Request, d *store.TaskDetail, entry int64, n int) (old, now string, ok bool) {
	at := slices.IndexFunc(d.Log, func(e store.Entry) bool { return e.ID == entry })
	if at < 0 || n < 0 {
		return "", "", false
	}
	if e := &d.Log[at]; e.Kind == "comment" {
		if n >= len(e.History) || e.History[n].Action == "delete" || e.History[n].PurgedAt != "" {
			return "", "", false
		}
		now = e.Text
		if n+1 < len(e.History) {
			next := e.History[n+1]
			if next.PurgedAt != "" {
				return "", "", false
			}
			now = next.Text
		}
		return e.History[n].Text, now, true
	}
	changes := store.ChangesOf(&d.Log[at])
	if n >= len(changes) || changes[n].Old == "" || changes[n].Field == "" {
		return "", "", false
	}
	c := changes[n]
	for i := at + 1; i < len(d.Log); i++ {
		if d.Log[i].Kind == "comment" {
			continue
		}
		for _, next := range store.ChangesOf(&d.Log[i]) {
			same := c.Key == "" && next.Key == "" && next.Field == c.Field || c.Key != "" && next.Key == c.Key
			if same && (next.Old != "" || next.Added || next.Key != "") {
				return c.Old, next.Old, true
			}
		}
	}
	switch {
	case c.Key != "":
		now, ok = a.fieldText(r, d, c.Key)
		return c.Old, now, ok
	case c.Field == "Description":
		return c.Old, d.Description, true
	case c.Field == "References":
		return c.Old, d.Refs, true
	}
	return "", "", false
}

// fieldText is today's value of an own field as the journal writes it; not ok when the issue does not show the field.
func (a *app) fieldText(r *http.Request, d *store.TaskDetail, key string) (string, bool) {
	defs := a.customDefs(r.Context())
	i := slices.IndexFunc(defs, func(f jql.ApiField) bool { return f.Key == key })
	if i < 0 || defs[i].Archived {
		return "", false
	}
	raw, ok := d.Values[key]
	if !ok {
		screen, err := a.svc.Fields().Screen(r.Context(), d.Project, d.Type)
		if err != nil {
			return "", false
		}
		for _, f := range screen.Fields {
			if f.Key == key {
				return "", true
			}
		}
		return "", false
	}
	name := func(id string) string {
		for _, o := range defs[i].Options {
			if o.ID == id {
				return o.Name
			}
		}
		return id
	}
	var s string
	var ids []string
	switch {
	case defs[i].FieldType == issue.TypeNumber:
		return string(raw), true
	case json.Unmarshal(raw, &ids) == nil:
		for i := range ids {
			ids[i] = name(ids[i])
		}
		return strings.Join(ids, ", "), true
	case json.Unmarshal(raw, &s) == nil && defs[i].FieldType == issue.TypeSelect:
		return name(s), true
	}
	return s, true
}
