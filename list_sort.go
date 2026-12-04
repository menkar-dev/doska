package main

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Сортировка списка задач по заголовку столбца (DOSKA-66): ORDER BY запроса
// переписывается на сервере по позициям лексера JQL, а не регулярным
// выражением — «order by» внутри строки в кавычках за сортировку не сойдёт.

// listCol — столбец таблицы списка: что показывать и по какому ключу JQL его сортировать.
type listCol struct {
	Key   string // data-col и имя в localStorage
	Label string
	Order string // ключ ORDER BY; пусто — столбец не сортируется
	Desc  bool   // первый щелчок сортирует по убыванию (даты — свежие сверху)
	Num   bool
	Hide  bool // на узком экране прячется
	Fixed bool // не отключается в «Columns»
}

var listCols = []listCol{
	{Key: "id", Label: "ID", Order: "key", Fixed: true}, // j/k/x ходят по ссылкам ID
	{Key: "summary", Label: "Summary", Order: "title", Fixed: true},
	{Key: "state", Label: "State", Order: "status"},
	{Key: "priority", Label: "Priority", Order: "priority"},
	{Key: "assignee", Label: "Assignee", Order: "assignee", Hide: true},
	{Key: "sp", Label: "SP", Order: "estimate", Num: true, Hide: true},
	{Key: "updated", Label: "Updated", Order: "updated", Desc: true, Hide: true},
}

// orderAlias — псевдонимы полей сортировки к одному имени.
func orderAlias(f string) string {
	switch f = strings.ToLower(f); f {
	case "id":
		return "key"
	case "summary":
		return "title"
	case "points":
		return "estimate"
	}
	return f
}

// jqlOrderSplit делит запрос на условие и хвост ORDER BY по позиции токена order.
// ok=false — запрос не разобрался или сортировки в нём нет (тогда head — весь запрос).
func jqlOrderSplit(src string) (head, field string, desc, ok bool) {
	src = strings.TrimSpace(src)
	toks, err := lexJQL(src)
	if err != nil {
		return src, "", false, false
	}
	rs := []rune(src)
	for i := 0; i+1 < len(toks); i++ {
		if !toks[i].is("order") || !toks[i+1].is("by") {
			continue
		}
		head = strings.TrimSpace(string(rs[:toks[i].pos-1]))
		if i+2 < len(toks) && (toks[i+2].kind == jWord || toks[i+2].kind == jStr) {
			field = orderAlias(toks[i+2].s)
			desc = i+3 < len(toks) && toks[i+3].is("desc")
		}
		return head, field, desc, true
	}
	return src, "", false, false
}

// listHead — заголовок столбца: ссылка сортировки и текущее состояние.
type listHead struct {
	listCol
	URL    string // пусто — столбец не сортируется или запрос не разобрался
	Sorted bool
	Desc   bool
}

// listHeads строит заголовки: щелчок по несортированному — по возрастанию
// (даты — по убыванию), по уже сортированному — в обратную сторону.
func listHeads(src string, archived bool) []listHead {
	head, cur, curDesc, hasOrder := jqlOrderSplit(src)
	_, err := lexJQL(strings.TrimSpace(src))
	out := make([]listHead, len(listCols))
	for i, c := range listCols {
		h := listHead{listCol: c}
		if c.Order != "" && err == nil {
			h.Sorted = hasOrder && cur == orderAlias(c.Order)
			h.Desc = h.Sorted && curDesc
			desc := c.Desc
			if h.Sorted {
				desc = !curDesc
			}
			q := strings.TrimSpace(head + " ORDER BY " + c.Order)
			if desc {
				q += " DESC"
			}
			v := url.Values{"jql": {q}}
			if archived {
				v.Set("archived_projects", "1")
			}
			h.URL = "/search?" + v.Encode()
		}
		out[i] = h
	}
	return out
}

// enCategory — подписи категорий для английских экранов: общий словарь
// categories пока русский (i18n — отдельная карточка), список поиска уже английский.
var enCategory = map[string]string{
	"Бэклог": "Backlog", "В работе": "Active", "Ждёт": "Waiting", "Готово": "Done", "Отменено": "Cancelled",
}

func englishBulk(opts []bulkOption) []bulkOption {
	out := make([]bulkOption, len(opts))
	for i, o := range opts {
		l := strings.TrimSuffix(o.Label, " (по категории)")
		if en, ok := enCategory[l]; ok {
			o.Label = en + " (by category)"
		}
		out[i] = o
	}
	return out
}

// ago — «4 min ago», «yesterday», «Dec 2»: когда задача менялась, для столбца Updated.
func ago(stamp string) string {
	t, err := time.Parse(timeLayout, stamp)
	if err != nil {
		return stamp
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " h ago"
	case d < 48*time.Hour:
		return "yesterday"
	case t.Year() == time.Now().Year():
		return t.In(time.Local).Format("Jan 2")
	}
	return t.In(time.Local).Format("Jan 2, 2006")
}
