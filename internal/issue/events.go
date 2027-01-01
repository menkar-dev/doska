package issue

import (
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

type Fld string

func (f Fld) Text(lang string) string { return i18n.Tr(lang, "fld.h."+string(f)) }

type Typ string

func (t Typ) Text(lang string) string { return StandardTypes.Name(lang, string(t)) }

// The stored key and label are a fallback for a removed status. The store sets ID from (WF, Key);
// entries with ID 0 are read by key.
type St struct {
	WF, ID   int64
	Key, Lab string
}

func (s St) Text(string) string { return s.Lab }

// Reading takes the current key of the status by ID.
type StKey struct {
	WF, ID int64
	Key    string
}

func (s StKey) Text(string) string { return s.Key }

type Cat string

func (c Cat) Text(lang string) string { return i18n.Tr(lang, "cat."+string(c)) }

// Empty values are skipped.
type Paren []any

func (p Paren) Items(lang string) []string {
	var out []string
	for _, a := range p {
		var s string
		switch x := a.(type) {
		case i18n.Texter:
			s = x.Text(lang)
		case string:
			s = x
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (p Paren) Text(lang string) string {
	var b strings.Builder
	for _, s := range p.Items(lang) {
		b.WriteString(" (" + s + ")")
	}
	return b.String()
}

func Ev(key string, a ...any) i18n.M { return i18n.M{Key: key, Args: a} }

func Join(parts ...i18n.M) i18n.M {
	a := make([]any, len(parts))
	for i, p := range parts {
		a[i] = p
	}
	return i18n.M{Key: i18n.EvJoinKey, Args: a}
}

func StOf(w *workflow.Workflow, st *workflow.WStatus) St {
	return St{WF: w.ID, Key: st.Key, Lab: st.Label}
}

func PriorityLabel(p int) string { return "P" + strconv.Itoa(p) }

func OptStr(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func OptID(p *int64) string {
	if p == nil {
		return "—"
	}
	return strconv.FormatInt(*p, 10)
}

func OptInt(p *int) string {
	if p == nil {
		return "—"
	}
	return strconv.Itoa(*p)
}

// The old text is kept whole: the log is the only place to restore it from.
func TextChange(field Fld, old string, reason Paren) i18n.M {
	if old == "" {
		return Ev("ev.text_added", field, reason)
	}
	return Ev("ev.text_changed", field, reason, old)
}

func joinWith(sep string, parts ...i18n.M) i18n.M {
	m := Join(parts...)
	if sep == "; " {
		m.Key = i18n.EvJoinSemi
	}
	return m
}
