// Пакет sqlq собирает динамический SQL так, что текст запроса состоит только из констант кода,
// а значения клиента попадают в него одними плейсхолдерами `?` с аргументами.
package sqlq

import "strings"

// lit — тип параметра Const и Join: строка времени выполнения напрямую не подставляется.
// Дженерик и reflect это обходят — их ловит sqlguard (TestFragCannotBeForged).
type lit string

// Frag — кусок SQL: текст из констант и аргументы его плейсхолдеров по порядку.
type Frag struct {
	sql  string
	args []any
}

// Const — фрагмент из константы. Строка времени выполнения напрямую не компилируется:
//
//	var s string
//	sqlq.Const(s) // cannot use s (variable of type string) as sqlq.lit value
func Const(s lit) Frag { return Frag{sql: string(s)} }

// Arg — один плейсхолдер `?` со значением.
func Arg(v any) Frag { return Frag{sql: "?", args: []any{v}} }

// In — список `?,?,…` по числу значений; пустой список даёт пустой текст (`IN ()`): проверяйте длину до вызова.
func In[T any](vals []T) Frag {
	f := Frag{args: make([]any, len(vals))}
	for i, v := range vals {
		f.args[i] = v
	}
	f.sql = strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",")
	return f
}

// Cat склеивает фрагменты встык.
func Cat(parts ...Frag) Frag { return Join("", parts...) }

// Join склеивает фрагменты через разделитель-константу.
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

// SQL — текст запроса.
func (f Frag) SQL() string { return f.sql }

// Args — аргументы плейсхолдеров по порядку.
func (f Frag) Args() []any { return append([]any(nil), f.args...) }
