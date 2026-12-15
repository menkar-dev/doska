package issue

import (
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Аргументы событий журнала: хранилище кодирует их в JSON и читает обратно, текст
// собирается при чтении на языке читателя.

// Fld — имя поля журнала (английское, как в панели): текст — fld.h.<имя>.
type Fld string

func (f Fld) Text(lang string) string { return i18n.Tr(lang, "fld.h."+string(f)) }

// Typ — ключ типа задачи; текст по языку читателя.
type Typ string

func (t Typ) Text(lang string) string { return TypeName(lang, string(t)) }

// St — статус процесса: ключ и подпись при чтении берутся у статуса по ID, а записанные — запасные (статус мог
// исчезнуть). ID заполняет хранилище при записи события по (WF, Key); у прежних записей его нет (0), и они читаются
// по ключу в процессе WF.
type St struct {
	WF, ID   int64
	Key, Lab string
}

func (s St) Text(string) string { return s.Lab }

// StKey — ключ статуса в записи журнала настроек: при чтении берётся текущий ключ статуса по ID.
type StKey struct {
	WF, ID int64
	Key    string
}

func (s StKey) Text(string) string { return s.Key }

// Cat — ключ категории статуса; текст по языку читателя.
type Cat string

func (c Cat) Text(lang string) string { return i18n.Tr(lang, "cat."+string(c)) }

// Paren — пояснения в скобках после значения; пустые пропускаются.
type Paren []any

// Items — непустые пояснения текстом.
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

// Ev — событие: ключ каталога и позиционные аргументы.
func Ev(key string, a ...any) i18n.M { return i18n.M{Key: key, Args: a} }

// Join — несколько событий одной записью: «часть, часть».
func Join(parts ...i18n.M) i18n.M {
	a := make([]any, len(parts))
	for i, p := range parts {
		a[i] = p
	}
	return i18n.M{Key: i18n.EvJoinKey, Args: a}
}

// StOf — статус процесса w для записи в журнал.
func StOf(w *workflow.Workflow, st *workflow.WStatus) St {
	return St{WF: w.ID, Key: st.Key, Lab: st.Label}
}

func PriorityLabel(p int) string { return "P" + strconv.Itoa(p) }

// OptStr — «—» вместо пустой строки: так значения читаются в журнале.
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

// TextChange — событие о смене длинного текста. Прежний текст остаётся в журнале целиком:
// журнал — единственное место, откуда его можно вернуть.
func TextChange(field Fld, old string, reason Paren) i18n.M {
	if old == "" {
		return Ev("ev.text_added", field, reason)
	}
	return Ev("ev.text_changed", field, reason, old)
}

// joinWith — то же, что Join, но через «; ».
func joinWith(sep string, parts ...i18n.M) i18n.M {
	m := Join(parts...)
	if sep == "; " {
		m.Key = i18n.EvJoinSemi
	}
	return m
}
