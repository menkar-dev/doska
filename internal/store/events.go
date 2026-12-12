package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// События журнала задач и журнала настроек хранятся как ключ каталога (ev.*, au.*) и JSON-аргументы,
// текст собирается при чтении на языке читателя. Прежние записи без ключа показываются как были.

// Fld — имя поля журнала (английское, как в панели): текст — fld.h.<имя>.
type Fld string

const fldPrefix = "fld.h."

func (f Fld) Text(lang string) string { return i18n.Tr(lang, fldPrefix+string(f)) }

// Typ — ключ типа задачи; текст по языку читателя.
type Typ string

func (t Typ) Text(lang string) string { return TypeNameLang(lang, string(t)) }

// St — статус процесса: подпись при чтении берётся из процесса, а записанная — запасная
// (процесс или статус могли исчезнуть).
type St struct {
	WF       int64
	Key, Lab string
}

func (s St) Text(string) string { return s.Lab }

// Cat — ключ категории статуса; текст по языку читателя.
type Cat string

func (c Cat) Text(lang string) string { return i18n.Tr(lang, "cat."+string(c)) }

// Paren — пояснения в скобках после значения; пустые пропускаются.
type Paren []any

// items — непустые пояснения текстом.
func (p Paren) items(lang string) []string {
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
	for _, s := range p.items(lang) {
		b.WriteString(" (" + s + ")")
	}
	return b.String()
}

// ev — событие: ключ каталога и позиционные аргументы.
func ev(key string, a ...any) i18n.M { return i18n.M{Key: key, Args: a} }

// evJoin — несколько событий одной записью: «часть, часть».
func evJoin(parts ...i18n.M) i18n.M {
	a := make([]any, len(parts))
	for i, p := range parts {
		a[i] = p
	}
	return i18n.M{Key: i18n.EvJoinKey, Args: a}
}

// evJoinWith — то же, но через «; ».
func evJoinWith(sep string, parts ...i18n.M) i18n.M {
	m := evJoin(parts...)
	if sep == "; " {
		m.Key = i18n.EvJoinSemi
	}
	return m
}

// evPlain — текст события на языке по умолчанию: запасной в колонке text.
func evPlain(e i18n.M) string { return e.Text(i18n.DefaultLng) }

func encodeArg(a any) any {
	switch x := a.(type) {
	case i18n.K:
		return map[string]any{"$": "k", "k": x.Key}
	case i18n.M:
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
			return i18n.K{Key: str("k")}
		case "m":
			return i18n.M{Key: str("k"), Args: list()}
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
	wfs  map[int64]*workflow.Workflow
}

func (s *Store) renderer(ctx context.Context) *evRender {
	r := &evRender{s: s, lang: i18n.LangOfCtx(ctx), wfs: map[int64]*workflow.Workflow{}}
	var ids []int64
	if rows, err := s.DB.QueryContext(ctx, `SELECT id FROM workflows`); err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	for _, id := range ids {
		if w, err := LoadWorkflow(s.DB, id); err == nil {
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
		case i18n.M:
			a = i18n.M{Key: x.Key, Args: r.live(x.Args)}
		case Paren:
			a = Paren(r.live(x))
		}
		out[i] = a
	}
	return out
}

func (r *evRender) workflow(id int64) *workflow.Workflow { return r.wfs[id] }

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
	if out = i18n.MsgText(lang, key, r.live(a)); unfit(key, a, out) {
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
	m := i18n.M{Key: key.String, Args: r.live(a)}
	text := m.Text(r.lang)
	if unfit(m.Key, a, text) {
		return
	}
	e.Ev, e.Text, e.Changes = &m, text, evChanges(r.lang, m)
}

// knownKey — ключ есть в каталоге; неизвестный (запись от более нового бинаря) показывается сохранённым текстом.
func knownKey(key string) bool {
	_, ok := i18n.Catalogs[i18n.DefaultLng][key]
	return key != "" && ok
}

// unfit — аргументы не подошли строке каталога: их нет при глаголах в строке или fmt пожаловался.
func unfit(key string, args []any, out string) bool {
	return strings.Contains(out, "%!") || len(args) == 0 && strings.Contains(i18n.Catalogs[i18n.DefaultLng][key], "%")
}

// nullKey — значение колонки key/args: пусто — NULL.
func nullKey(s string) any {
	if s == "" {
		return nil
	}
	return s
}
