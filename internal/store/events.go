package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

// События журнала задач и журнала настроек хранятся как ключ каталога (ev.*, au.*) и JSON-аргументы,
// текст собирается при чтении на языке читателя. Прежние записи без ключа показываются как были.

// Аргументы событий (Fld, Typ, St, Cat, Paren) и сборка события живут в internal/issue: правила правки
// складывают события сами, хранилище только кодирует их в JSON и читает обратно.
type (
	Fld   = issue.Fld
	Typ   = issue.Typ
	St    = issue.St
	Cat   = issue.Cat
	Paren = issue.Paren
	Dur   = issue.Dur
	StKey = issue.StKey
)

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
		m := map[string]any{"$": "s", "wf": x.WF, "k": x.Key, "l": x.Lab}
		if x.ID != 0 {
			m["id"] = x.ID
		}
		return m
	case StKey:
		m := map[string]any{"$": "sk", "wf": x.WF, "k": x.Key}
		if x.ID != 0 {
			m["id"] = x.ID
		}
		return m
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

// marshalArgs — аргументы события как JSON для колонки args. Статусы записываются номером: он переживает
// переименование ключа; q читает статусы в той же транзакции, где пишется событие.
func marshalArgs(ctx context.Context, q Querier, args []any) string {
	b, _ := json.Marshal(encodeArgs(withStatusIDs(ctx, q, args)))
	return string(b)
}

// withStatusIDs ставит номера статусам (WF, Key) из аргументов; не нашлось — номера нет, запись читается по ключу.
func withStatusIDs(ctx context.Context, q Querier, args []any) []any {
	out := make([]any, len(args))
	find := func(wf int64, key string) int64 {
		if wf == 0 || key == "" {
			return 0
		}
		if s, found, err := (statusRepo{q: q}).ByKey(ctx, wf, key); err == nil && found {
			return s.ID
		}
		return 0
	}
	for i, a := range args {
		switch x := a.(type) {
		case St:
			if x.ID == 0 {
				x.ID = find(x.WF, x.Key)
			}
			a = x
		case StKey:
			if x.ID == 0 {
				x.ID = find(x.WF, x.Key)
			}
			a = x
		case i18n.M:
			a = i18n.M{Key: x.Key, Args: withStatusIDs(ctx, q, x.Args)}
		case Paren:
			a = Paren(withStatusIDs(ctx, q, x))
		}
		out[i] = a
	}
	return out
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
			id, _ := x["id"].(json.Number)
			sid, _ := id.Int64()
			return St{WF: wf, ID: sid, Key: str("k"), Lab: str("l")}
		case "sk":
			num, _ := x["wf"].(json.Number)
			wf, _ := num.Int64()
			id, _ := x["id"].(json.Number)
			sid, _ := id.Int64()
			return StKey{WF: wf, ID: sid, Key: str("k")}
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
	lang string
	wfs  map[int64]*workflow.Workflow
	sts  map[int64]issue.Status // текущие статусы по номеру: по ним читаются записанные номером
}

func (s *Store) renderer(ctx context.Context) *evRender { return newRenderer(ctx, s.DB) }

func newRenderer(ctx context.Context, q Querier) *evRender {
	r := &evRender{lang: i18n.LangOfCtx(ctx), wfs: map[int64]*workflow.Workflow{}, sts: map[int64]issue.Status{}}
	if all, err := (statusRepo{q: q}).All(ctx); err == nil {
		for _, s := range all {
			r.sts[s.ID] = s
		}
	}
	for _, id := range workflowIDs(ctx, q) {
		if w, found, err := (workflowRepo{q: q}).Workflow(ctx, id); err == nil && found {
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
			if cur, ok := r.sts[x.ID]; ok && x.ID != 0 {
				x.WF, x.Key, x.Lab = cur.WorkflowID, cur.Key, cur.Label
			} else if w := r.workflow(x.WF); w != nil {
				if st := w.Status(x.Key); st != nil {
					x.Lab = st.Label
				}
			}
			a = x
		case StKey:
			if cur, ok := r.sts[x.ID]; ok && x.ID != 0 {
				x.WF, x.Key = cur.WorkflowID, cur.Key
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
