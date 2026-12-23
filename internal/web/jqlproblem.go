package web

import (
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

// jqlProblem — запрос не разобрался: что показывает обычная страница (доска, бэклог, поиск).
type jqlProblem struct {
	Param   string // имя параметра и поля: jql или bq
	Query   string
	Pos     int // с единицы; 0 — позиции нет
	Message string
	// Before, Mark, After — место ошибки в запросе.
	Before, Mark, After string
	Fixes               []jqlFixLink
}

type jqlFixLink struct{ Text, URL string }

const jqlContext = 24

// jqlProblem — nil, если запрос разбирается: тогда отказ страницы не из-за него.
func (a *app) jqlProblem(r *http.Request, param, query string) *jqlProblem {
	se, err := a.svc.Suggest().Explain(r.Context(), query)
	if err != nil {
		logFailure(r, http.StatusInternalServerError, err)
		return nil
	}
	if se == nil {
		return nil
	}
	se.Localize(langOf(r))
	p := &jqlProblem{Param: param, Query: query, Pos: se.Pos, Message: se.Message}
	if se.Pos > 0 {
		rs := []rune(query)
		i := min(se.Pos-1, len(rs))
		j := i
		for j < len(rs) && !unicode.IsSpace(rs[j]) && !strings.ContainsRune("(),", rs[j]) {
			j++
		}
		if j == i {
			j = min(i+1, len(rs))
		}
		p.Before, p.Mark, p.After = string(rs[max(0, i-jqlContext):i]), string(rs[i:j]), string(rs[j:min(len(rs), j+jqlContext)])
		if p.Mark == "" {
			p.Mark = "␣"
		}
	}
	for _, f := range se.Fixes {
		q := url.Values{}
		for k, v := range r.URL.Query() {
			if k != "filter" {
				q[k] = v
			}
		}
		q.Set(param, f.Query)
		p.Fixes = append(p.Fixes, jqlFixLink{f.Text, r.URL.Path + "?" + q.Encode()})
	}
	return p
}
