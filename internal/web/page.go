package web

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Общая курсорная пагинация коллекций: limit, sort, cursor и конверт ответа.
// Курсор непрозрачный: id последней выданной записи + sort + хэш фильтров;
// с другими sort или фильтрами он не принимается (400).

// pageSpec — правила коллекции: Sorts[0] — порядок по умолчанию, "-x" — по убыванию.
type pageSpec struct {
	DefaultLimit, MaxLimit int
	Sorts                  []string
}

// pageReq — разобранные параметры страницы; After/HasAfter — id из курсора.
type pageReq struct {
	Limit    int
	Sort     string
	After    int64
	HasAfter bool
	filter   string
}

func (p pageReq) Desc() bool { return strings.HasPrefix(p.Sort, "-") }

// pageOf — конверт ответа коллекции.
type pageOf struct {
	Items      any     `json:"items"`
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
	Total      int     `json:"total"`
}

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

// parsePage разбирает limit/sort/cursor; filterKey — всё, что меняет выборку и должно совпасть с курсором.
func parsePage(q url.Values, spec pageSpec, filterKey string) (pageReq, error) {
	p := pageReq{Sort: spec.Sorts[0], filter: filterHash(filterKey)}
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
		if p.After, err = decodeCursor(c, p); err != nil {
			return p, err
		}
		p.HasAfter = true
	}
	return p, nil
}

// Envelope собирает ответ; lastID — id последнего элемента страницы.
func (p pageReq) Envelope(items any, hasMore bool, total int, lastID int64) pageOf {
	out := pageOf{Items: items, HasMore: hasMore, Total: total}
	if hasMore {
		c := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%s|%s", lastID, p.Sort, p.filter)))
		out.NextCursor = &c
	}
	return out
}

func filterHash(key string) string {
	h := sha256.Sum256([]byte(strings.ToLower(key)))
	return hex.EncodeToString(h[:4])
}

func decodeCursor(c string, p pageReq) (int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	parts := strings.Split(string(raw), "|")
	if err != nil || len(parts) != 3 || parts[1] != p.Sort || parts[2] != p.filter {
		return 0, i18n.Invalid("err.read.bad_cursor")
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || id < 0 {
		return 0, i18n.Invalid("err.read.bad_cursor")
	}
	return id, nil
}
