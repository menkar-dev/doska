// Package sqlq builds dynamic SQL from constants of the code; values come in only as `?` with arguments.
package sqlq

import "strings"

// lit keeps runtime strings out of Const and Join. Generics and reflect get around it; sqlguard catches those.
type lit string

// Frag is a piece of SQL with the arguments of its placeholders in order.
type Frag struct {
	sql  string
	args []any
}

// Const does not compile with a runtime string:
//
//	var s string
//	sqlq.Const(s) // cannot use s (variable of type string) as sqlq.lit value
func Const(s lit) Frag { return Frag{sql: string(s)} }

func Arg(v any) Frag { return Frag{sql: "?", args: []any{v}} }

// In is `?,?,…` for the values. Check the length first: no values give `IN ()`.
func In[T any](vals []T) Frag {
	f := Frag{args: make([]any, len(vals))}
	for i, v := range vals {
		f.args[i] = v
	}
	f.sql = strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",")
	return f
}

func Cat(parts ...Frag) Frag { return Join("", parts...) }

func Join(sep lit, parts ...Frag) Frag {
	var b strings.Builder
	var args []any
	for i, p := range parts {
		if i > 0 {
			b.WriteString(string(sep))
		}
		b.WriteString(p.sql)
		args = append(args, p.args...)
	}
	return Frag{sql: b.String(), args: args}
}

func (f Frag) SQL() string { return f.sql }

func (f Frag) Args() []any { return append([]any(nil), f.args...) }
