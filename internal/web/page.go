package web

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Единая пагинация коллекций REST: limit, sort, cursor и конверт ответа.
//
// Курсор — keyset: значения ключа сортировки последней выданной записи и её id как
// тай-брейк. Он непрозрачный и привязан к sort и к хэшу фильтров (путь + параметры
// выборки): с другими sort или фильтрами не принимается (400).

// pageSpec — правила коллекции: Sorts[0] — порядок по умолчанию, "-x" — по убыванию.
type pageSpec struct {
	DefaultLimit, MaxLimit int
	Sorts                  []string
}

// stdPaging — пределы по умолчанию для всех коллекций; sorts задаёт ресурс.
func stdPaging(sorts ...string) pageSpec {
	return pageSpec{DefaultLimit: 50, MaxLimit: 500, Sorts: sorts}
}

// pageReq — разобранные параметры страницы; HasAfter — в запросе был курсор (K, AfterID — из него).
type pageReq struct {
	Limit    int
	Sort     string
	K        []string
	AfterID  string
	HasAfter bool
	filter   string
}

func (p pageReq) Desc() bool { return strings.HasPrefix(p.Sort, "-") }

// After — id из курсора числом (коллекции с числовым id).
func (p pageReq) After() int64 {
	n, _ := strconv.ParseInt(p.AfterID, 10, 64)
	return n
}

// pageOf — конверт ответа коллекции; Total — nil (null), когда посчитать дорого или нельзя.
type pageOf struct {
	Items      any     `json:"items"`
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
	Total      *int    `json:"total"`
}

func intp(n int) *int { return &n }

// foreignParams — параметры постраничности прежних схем: молча игнорировать их нельзя,
// клиент решил бы, что листает.
var foreignParams = []string{"before", "after", "offset", "page", "next_before"}

func nonNegParam(q url.Values, name string, def int) (int, error) {
	v := q.Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, i18n.Invalid("err.read.bad_param", name, v)
	}
	return n, nil
}

// enumParam проверяет значение перечислимого фильтра (пустое — не задан) без учёта регистра.
func enumParam(q url.Values, name string, allowed ...string) error {
	for _, raw := range q[name] {
		for _, v := range strings.Split(raw, ",") {
			v = strings.ToLower(strings.TrimSpace(v))
			if v == "" {
				continue
			}
			ok := false
			for _, a := range allowed {
				ok = ok || a == v
			}
			if !ok {
				return i18n.Invalid("err.read.bad_enum", name, v, strings.Join(allowed, ", "))
			}
		}
	}
	return nil
}

// parsePage разбирает limit/sort/cursor; filterKey — всё, что меняет выборку и должно совпасть с курсором.
func parsePage(q url.Values, spec pageSpec, filterKey string) (pageReq, error) {
	p := pageReq{Sort: spec.Sorts[0], filter: filterHash(filterKey)}
	for _, name := range foreignParams {
		if _, ok := q[name]; ok {
			return p, i18n.Invalid("err.read.unknown_param", name)
		}
	}
	var err error
	if p.Limit, err = nonNegParam(q, "limit", spec.DefaultLimit); err != nil {
		return p, err
	}
	if p.Limit == 0 || p.Limit > spec.MaxLimit {
		return p, i18n.Invalid("err.read.bad_param", "limit", q.Get("limit"))
	}
	if v := q.Get("sort"); v != "" {
		ok := false
		for _, s := range spec.Sorts {
			ok = ok || s == v
		}
		if !ok {
			return p, i18n.Invalid("err.read.bad_param", "sort", v)
		}
		p.Sort = v
	}
	if c := q.Get("cursor"); c != "" {
		if err = decodeCursor(c, &p); err != nil {
			return p, err
		}
		p.HasAfter = true
	}
	return p, nil
}

type cursorBody struct {
	K  []string `json:"k"`
	ID string   `json:"id"`
	S  string   `json:"s"`
	F  string   `json:"f"`
}

func (p pageReq) cursor(k []string, id string) *string {
	b, _ := json.Marshal(cursorBody{K: k, ID: id, S: p.Sort, F: p.filter})
	c := base64.RawURLEncoding.EncodeToString(b)
	return &c
}

// Envelope собирает ответ коллекции, листаемой по одному id (журнал, SQL-keyset по id).
func (p pageReq) Envelope(items any, hasMore bool, total int, lastID int64) pageOf {
	return p.EnvelopeTotal(items, hasMore, intp(total), lastID)
}

// EnvelopeTotal — то же с необязательным total.
func (p pageReq) EnvelopeTotal(items any, hasMore bool, total *int, lastID int64) pageOf {
	out := pageOf{Items: items, HasMore: hasMore, Total: total}
	if hasMore {
		out.NextCursor = p.cursor(nil, strconv.FormatInt(lastID, 10))
	}
	return out
}

func filterHash(key string) string {
	h := sha256.Sum256([]byte(strings.ToLower(key)))
	return hex.EncodeToString(h[:4])
}

func decodeCursor(c string, p *pageReq) error {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	var b cursorBody
	if err != nil || json.Unmarshal(raw, &b) != nil || b.S != p.Sort || b.F != p.filter || b.ID == "" {
		return i18n.Invalid("err.read.bad_cursor")
	}
	p.K, p.AfterID = b.K, b.ID
	return nil
}

// Кодировщики ключей сортировки: порядок кортежа строк совпадает с порядком записей,
// поэтому «после курсора» — обычное сравнение строк, без знания типа поля.

// kn — целое по возрастанию.
func kn(n int64) string { return fmt.Sprintf("%020d", uint64(n)^(1<<63)) }

// knd — целое по убыванию.
func knd(n int64) string { return fmt.Sprintf("%020d", ^(uint64(n) ^ (1 << 63))) }

// ks — строка по возрастанию без учёта регистра.
func ks(s string) string { return strings.ToLower(s) }

// ksd — строка по убыванию: байты инвертируются, терминатор 0xFF ставит короткую строку после длинной.
func ksd(s string) string {
	b := []byte(s)
	out := make([]byte, 0, len(b)+1)
	for _, c := range b {
		out = append(out, 255-c)
	}
	return hex.EncodeToString(append(out, 255))
}

// kz — «пусто в конец» (v == "") при возрастании: пустое значение сортируется после любого.
func kz(v string) string {
	if v == "" {
		return "z"
	}
	return "a" + v
}

// cmpID сравнивает id: числа — как числа, остальное — как строки.
func cmpID(a, b string) int {
	x, e1 := strconv.ParseInt(a, 10, 64)
	y, e2 := strconv.ParseInt(b, 10, 64)
	if e1 == nil && e2 == nil {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	return strings.Compare(a, b)
}

func cmpKeys(a, b []string, ida, idb string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := strings.Compare(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmpID(ida, idb)
}

// paginate упорядочивает items по keys (nil — оставить порядок источника, например
// ORDER BY из JQL), отрезает страницу после курсора и собирает конверт. Хранилище
// отдаёт коллекцию целиком: годится для справочников и списков, помещающихся в память;
// растущие по id (активность, уведомления, аудит) листаются в SQL.
func paginate[T any](p pageReq, items []T, id func(T) string, keys func(T) []string) ([]T, pageOf, error) {
	type rec struct {
		it T
		k  []string
		id string
	}
	rs := make([]rec, len(items))
	for i, it := range items {
		rs[i] = rec{it: it, id: id(it)}
		if keys != nil {
			rs[i].k = keys(it)
		}
	}
	start := 0
	if keys != nil {
		sort.SliceStable(rs, func(i, j int) bool { return cmpKeys(rs[i].k, rs[j].k, rs[i].id, rs[j].id) < 0 })
		if p.HasAfter {
			for start < len(rs) && cmpKeys(rs[start].k, p.K, rs[start].id, p.AfterID) <= 0 {
				start++
			}
		}
	} else if p.HasAfter {
		off, err := strconv.Atoi(strings.Join(p.K, ""))
		if err != nil || off < 0 {
			return nil, pageOf{}, i18n.Invalid("err.read.bad_cursor")
		}
		start = -1
		if off > 0 && off <= len(rs) && rs[off-1].id == p.AfterID {
			start = off
		} else { // состав сдвинулся: ищем опорную запись, нет её — остаёмся на смещении
			for i := range rs {
				if rs[i].id == p.AfterID {
					start = i + 1
					break
				}
			}
		}
		if start < 0 {
			start = min(off, len(rs))
		}
	}
	end := start + p.Limit
	more := end < len(rs)
	if end > len(rs) {
		end = len(rs)
	}
	page := make([]T, 0, end-start)
	for _, r := range rs[start:end] {
		page = append(page, r.it)
	}
	out := pageOf{Items: page, HasMore: more, Total: intp(len(rs))}
	if more {
		last := rs[end-1]
		k := last.k
		if keys == nil {
			k = []string{strconv.Itoa(end)}
		}
		out.NextCursor = p.cursor(k, last.id)
	}
	return page, out, nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// numAfter — id из курсора числом для коллекций, листаемых в SQL; нечисловой — подмена курсора.
func (p pageReq) numAfter() (int64, error) {
	if !p.HasAfter {
		return 0, nil
	}
	n, err := strconv.ParseInt(p.AfterID, 10, 64)
	if err != nil || n <= 0 {
		return 0, i18n.Invalid("err.read.bad_cursor")
	}
	return n, nil
}
