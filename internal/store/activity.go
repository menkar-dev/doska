package store

// Лента активности страницы задачи: комментарии, история изменений и списанное
// время одной лентой по времени, с вкладками All / Comments / History / Time.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// actGroupWindow — события одного автора ближе этого — одна правка: PATCH
// пишет их одной транзакцией, но метки времени могут разойтись на миллисекунды.
const actGroupWindow = 2 * time.Second

// actFieldNames — поля журнала (internal/issue, update.go) по-английски, как в панели.
var actFieldNames = map[string]string{
	"Заголовок":   "Summary",
	"Тип":         "Type",
	"Статус":      "State",
	"Приоритет":   "Priority",
	"Исполнитель": "Assignee",
	"Срок":        "Due date",
	"Начало":      "Start date",
	"Оценка, SP":  "Estimation",
	"Оценка, ч":   "Original estimate",
	"Остаток, ч":  "Remaining",
	"Ценность":    "Value",
	"Метки":       "Labels",
	"Проект":      "Project",
	"Ключ":        "Key",
	"Версия":      "Fix version",
	"Спринт":      "Sprint",
	"Описание":    "Description",
	"Ссылки":      "References",
}

// reActField — начало «Поле: » известного поля; по нему же режется
// составное событие «Спринт: — → Sprint 4, Статус: Backlog → To Do».
var reActField = func() *regexp.Regexp {
	var names []string
	for k := range actFieldNames {
		names = append(names, regexp.QuoteMeta(k))
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	return regexp.MustCompile(`(?:^|, )(` + strings.Join(names, "|") + `): `)
}()

// actChange — одно изменение поля. Text — событие, которое не разобралось
// (связи, вложения, наблюдатели…): показывается как есть.
type actChange struct {
	Field string
	From  string
	To    string
	Note  string // «(причина)» после значения
	Old   string // прежний текст описания или ссылок
	Text  string
	Added bool // описание или ссылки появились впервые
}

// ActItem — запись ленты: комментарий, группа изменений или списанное время.
type ActItem struct {
	Kind    string // comment | history | time
	Author  string
	At      string
	Entry   *Entry      // comment
	Changes []actChange // history
	Work    *Worklog    // time
}

// ActivityView — лента задачи по возрастанию времени и счётчики вкладок.
type ActivityView struct {
	Items                    []ActItem
	Comments, History, Times int
}

// BuildActivity собирает ленту из журнала (по порядку записи) и журнала работ.
func BuildActivity(log []Entry, work []*Worklog) ActivityView {
	var a ActivityView
	for i := range log {
		e := &log[i]
		if e.Kind == "comment" {
			a.Items = append(a.Items, ActItem{Kind: "comment", Author: e.Author, At: e.At, Entry: e})
			a.Comments++
			continue
		}
		if (e.Ev != nil && e.Ev.Key == evWorkLogged) || (e.Ev == nil && strings.HasPrefix(e.Text, "Списано ")) {
			continue
		}
		ch := e.Changes
		if e.Ev == nil {
			ch = ParseEvent(e.Text)
		}
		if n := len(a.Items); n > 0 {
			last := &a.Items[n-1]
			if last.Kind == "history" && last.Author == e.Author && near(last.At, e.At) {
				last.Changes = append(last.Changes, ch...)
				last.At = e.At
				continue
			}
		}
		a.Items = append(a.Items, ActItem{Kind: "history", Author: e.Author, At: e.At, Changes: ch})
		a.History++
	}
	for _, w := range work {
		a.Items = append(a.Items, ActItem{Kind: "time", Author: w.Author, At: w.CreatedAt, Work: w})
		a.Times++
	}
	// Метки времени одного формата — строки сравниваются как время; журнал
	// работ вплетается по времени записи, порядок журнала внутри сохраняется.
	sort.SliceStable(a.Items, func(i, j int) bool { return a.Items[i].At < a.Items[j].At })
	return a
}

// near — две метки времени журнала не дальше окна одной правки.
func near(a, b string) bool {
	ta, err1 := time.Parse(TimeLayout, a)
	tb, err2 := time.Parse(TimeLayout, b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	d := tb.Sub(ta)
	return d >= -actGroupWindow && d <= actGroupWindow
}

// evChanges — событие с ключом как изменения полей ленты: смена поля, правка длинного текста,
// составная запись из нескольких; остальное — текстом.
func evChanges(lang string, m i18n.M) []actChange {
	argText := func(a any) string {
		switch x := a.(type) {
		case i18n.Texter:
			return x.Text(lang)
		case string:
			return x
		}
		return fmt.Sprint(a)
	}
	at := func(i int) any { // аргументы из базы: длина не гарантирована
		if i < len(m.Args) {
			return m.Args[i]
		}
		return ""
	}
	switch m.Key {
	case i18n.EvJoinKey:
		var out []actChange
		for _, a := range m.Args {
			if sub, ok := a.(i18n.M); ok {
				out = append(out, evChanges(lang, sub)...)
			}
		}
		return out
	case "ev.chg":
		f, ok := at(0).(Fld)
		if !ok {
			break
		}
		c := actChange{Field: string(f), From: argText(at(1)), To: argText(at(2))}
		if p, ok := at(3).(Paren); ok {
			c.Note = strings.Join(p.Items(lang), ", ")
		}
		return []actChange{c}
	case "ev.text_added", "ev.text_changed":
		f, ok := at(0).(Fld)
		if !ok {
			break
		}
		c := actChange{Field: string(f), Added: m.Key == "ev.text_added"}
		if p, ok := at(1).(Paren); ok {
			c.Note = strings.Join(p.Items(lang), ", ")
		}
		if !c.Added {
			c.Old = argText(at(2))
		}
		return []actChange{c}
	}
	return []actChange{{Text: m.Text(lang)}}
}

// ParseEvent разбирает событие журнала на изменения полей.
func ParseEvent(text string) []actChange {
	// Описание и ссылки: «Описание — изменено. Прежний текст:\n…» / «— добавлено».
	for ru, en := range map[string]string{"Описание": "Description", "Ссылки": "References"} {
		if !strings.HasPrefix(text, ru+" — ") {
			continue
		}
		rest := strings.TrimPrefix(text, ru+" — ")
		c := actChange{Field: en}
		if i := strings.Index(rest, ". Прежний текст:\n"); i >= 0 {
			c.Note, c.Old = noteOf(strings.TrimPrefix(rest[:i], "изменено")), rest[i+len(". Прежний текст:\n"):]
		} else {
			c.Added = true
			c.Note = noteOf(strings.TrimPrefix(rest, "добавлено"))
		}
		return []actChange{c}
	}
	locs := reActField.FindAllStringSubmatchIndex(text, -1)
	if len(locs) == 0 || locs[0][0] != 0 {
		return []actChange{{Text: text}}
	}
	// Составное событие пишет только перенос в спринт («Спринт: …, Статус: …»);
	// в остальных «, Поле: » — часть значения (заголовок, метки).
	if text[locs[0][2]:locs[0][3]] != "Спринт" {
		locs = locs[:1]
	}
	var out []actChange
	for i, l := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		field, body := text[l[2]:l[3]], text[l[1]:end]
		from, to, ok := strings.Cut(body, " → ")
		if !ok {
			return []actChange{{Text: text}}
		}
		c := actChange{Field: actFieldNames[field], From: from, To: to}
		// «(причина)» в конце — пояснение к правке, не часть значения.
		if j := strings.LastIndex(to, " ("); j > 0 && strings.HasSuffix(to, ")") && field != "Заголовок" {
			c.To, c.Note = to[:j], to[j+2:len(to)-1]
		}
		out = append(out, c)
	}
	return out
}

func noteOf(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		return s[1 : len(s)-1]
	}
	return s
}

// EmptyVal — пустое значение в журнале пишется «—» или ничем.
func EmptyVal(s string) bool { s = strings.TrimSpace(s); return s == "" || s == "—" || s == "-" }
