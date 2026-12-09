package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// События журнала задач и журнала настроек хранятся как ключ каталога (ev.*, au.*) и JSON-аргументы,
// текст собирается при чтении на языке читателя. Прежние записи без ключа показываются как были.

// Fld — имя поля журнала (английское, как в панели): текст — fld.h.<имя>.
type Fld string

const fldPrefix = "fld.h."

func (f Fld) Text(lang string) string { return tr(lang, fldPrefix+string(f)) }

// Typ — ключ типа задачи; текст по языку читателя.
type Typ string

func (t Typ) Text(lang string) string { return typeNameLang(lang, string(t)) }

// St — статус процесса: подпись при чтении берётся из процесса, а записанная — запасная
// (процесс или статус могли исчезнуть).
type St struct {
	WF       int64
	Key, Lab string
}

func (s St) Text(string) string { return s.Lab }

// Cat — ключ категории статуса; текст по языку читателя.
type Cat string

func (c Cat) Text(lang string) string { return tr(lang, "cat."+string(c)) }

// Paren — пояснения в скобках после значения; пустые пропускаются.
type Paren []any

// items — непустые пояснения текстом.
func (p Paren) items(lang string) []string {
	var out []string
	for _, a := range p {
		var s string
		switch x := a.(type) {
		case texter:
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
	for _, s := range p.items(lang) {
		b.WriteString(" (" + s + ")")
	}
	return b.String()
}

// joinSeps — ключи, склеивающие вложенные события без шаблона в каталоге.
var joinSeps = map[string]string{evJoinKey: ", ", evJoinSemi: "; "}

const (
	evJoinKey  = "ev.join"
	evJoinSemi = "ev.join_semi"
)

// ev — событие: ключ каталога и позиционные аргументы.
func ev(key string, a ...any) M { return M{Key: key, Args: a} }

// evJoin — несколько событий одной записью: «часть, часть».
func evJoin(parts ...M) M {
	a := make([]any, len(parts))
	for i, p := range parts {
		a[i] = p
	}
	return M{Key: evJoinKey, Args: a}
}

// evJoinWith — то же, но через «; ».
func evJoinWith(sep string, parts ...M) M {
	m := evJoin(parts...)
	if sep == "; " {
		m.Key = evJoinSemi
	}
	return m
}

// evPlain — текст события на языке по умолчанию: запасной в колонке text.
func evPlain(e M) string { return e.Text(defaultLng) }

func encodeArg(a any) any {
	switch x := a.(type) {
	case K:
		return map[string]any{"$": "k", "k": x.key}
	case M:
		return map[string]any{"$": "m", "k": x.Key, "a": encodeArgs(x.Args)}
	case Fld:
		return map[string]any{"$": "f", "v": string(x)}
	case Typ:
		return map[string]any{"$": "t", "v": string(x)}
	case Cat:
		return map[string]any{"$": "c", "v": string(x)}
	case Dur:
		return map[string]any{"$": "d", "v": int(x)}
	case St:
		return map[string]any{"$": "s", "wf": x.WF, "k": x.Key, "l": x.Lab}
	case Paren:
		return map[string]any{"$": "p", "a": encodeArgs(x)}
	case nil:
		return ""
	case string, bool, int, int64, float64:
		return x
	}
	return fmt.Sprint(a)
}

func encodeArgs(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		out[i] = encodeArg(a)
	}
	return out
}

// marshalArgs — аргументы события как JSON для колонки args.
func marshalArgs(args []any) string {
	b, _ := json.Marshal(encodeArgs(args))
	return string(b)
}

func decodeArg(v any) any {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n)
		}
		f, _ := x.Float64()
		return f
	case map[string]any:
		str := func(k string) string { s, _ := x[k].(string); return s }
		list := func() []any {
			l, _ := x["a"].([]any)
			out := make([]any, len(l))
			for i, e := range l {
				out[i] = decodeArg(e)
			}
			return out
		}
		switch str("$") {
		case "k":
			return K{str("k")}
		case "m":
			return M{Key: str("k"), Args: list()}
		case "f":
			return Fld(str("v"))
		case "t":
			return Typ(str("v"))
		case "c":
			return Cat(str("v"))
		case "d":
			num, _ := x["v"].(json.Number)
			n, _ := num.Int64()
			return Dur(n)
		case "s":
			num, _ := x["wf"].(json.Number)
			wf, _ := num.Int64()
			return St{WF: wf, Key: str("k"), Lab: str("l")}
		case "p":
			return Paren(list())
		}
		return ""
	}
	return v
}

// unmarshalArgs — обратное marshalArgs; битый JSON — ошибка, запись показывается запасным текстом.
func unmarshalArgs(raw string) ([]any, error) {
	var l []any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&l); err != nil {
		return nil, err
	}
	for i := range l {
		l[i] = decodeArg(l[i])
	}
	return l, nil
}

// evRender — чтение событий на языке читателя. Процессы читаются сразу, до запросов записей:
// база с одним соединением не отвечает, пока открыты строки.
type evRender struct {
	s    *Store
	lang string
	wfs  map[int64]*Workflow
}

func (s *Store) renderer(ctx context.Context) *evRender {
	r := &evRender{s: s, lang: langOfCtx(ctx), wfs: map[int64]*Workflow{}}
	var ids []int64
	if rows, err := s.db.QueryContext(ctx, `SELECT id FROM workflows`); err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	for _, id := range ids {
		if w, err := loadWorkflow(s.db, id); err == nil {
			r.wfs[id] = w
		}
	}
	return r
}

// live подставляет в статусы текущие подписи процесса.
func (r *evRender) live(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		switch x := a.(type) {
		case St:
			if w := r.workflow(x.WF); w != nil {
				if st := w.Status(x.Key); st != nil {
					x.Lab = st.Label
				}
			}
			a = x
		case M:
			a = M{Key: x.Key, Args: r.live(x.Args)}
		case Paren:
			a = Paren(r.live(x))
		}
		out[i] = a
	}
	return out
}

func (r *evRender) workflow(id int64) *Workflow { return r.wfs[id] }

// text — текст записи: по ключу и аргументам, иначе (прежняя запись или битые аргументы) — как записан.
func (r *evRender) text(key, args, stored string) string {
	return r.textIn(r.lang, key, args, stored)
}

func (r *evRender) textIn(lang, key, args, stored string) (out string) {
	if !knownKey(key) {
		return stored
	}
	defer func() {
		if recover() != nil {
			out = stored
		}
	}()
	a, err := unmarshalArgs(args)
	if err != nil {
		return stored
	}
	if out = msgText(lang, key, r.live(a)); unfit(key, a, out) {
		return stored // аргументов меньше или не того типа, чем ждёт строка каталога
	}
	return out
}

// fill заполняет запись журнала: Ev и Text на языке читателя; прежняя запись (без ключа) остаётся как есть.
func (r *evRender) fill(e *Entry, key, args sql.NullString) {
	if !key.Valid || !knownKey(key.String) || e.Kind != "event" {
		return
	}
	defer func() { _ = recover() }() // аргументы не той формы: запись остаётся с сохранённым текстом
	a, err := unmarshalArgs(args.String)
	if err != nil {
		return
	}
	m := M{Key: key.String, Args: r.live(a)}
	text := m.Text(r.lang)
	if unfit(m.Key, a, text) {
		return
	}
	e.Ev, e.Text, e.Changes = &m, text, evChanges(r.lang, m)
}

// knownKey — ключ есть в каталоге; неизвестный (запись от более нового бинаря) показывается сохранённым текстом.
func knownKey(key string) bool {
	_, ok := catalogs[defaultLng][key]
	return key != "" && ok
}

// unfit — аргументы не подошли строке каталога: их нет при глаголах в строке или fmt пожаловался.
func unfit(key string, args []any, out string) bool {
	return strings.Contains(out, "%!") || len(args) == 0 && strings.Contains(catalogs[defaultLng][key], "%")
}

// nullKey — значение колонки key/args: пусто — NULL.
func nullKey(s string) any {
	if s == "" {
		return nil
	}
	return s
}

type langKey struct{}

// reqLang кладёт язык ответа в контекст запроса: по нему store собирает тексты журнала.
// Ставится внутри requireAuth — apiLang читает способ входа из контекста.
func reqLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(withLang(r.Context(), apiLang(r))))
	})
}

// withLang — язык, на котором читатель получит записи журнала.
func withLang(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, langKey{}, lang)
}

func langOfCtx(ctx context.Context) string {
	if l, ok := ctx.Value(langKey{}).(string); ok && validLang(l) {
		return l
	}
	return defaultLng
}
