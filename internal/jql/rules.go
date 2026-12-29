package jql

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/store"
)

// met — включён и все обязательные отмечены (пустой список тоже), unmet — есть неотмеченный обязательный, IS EMPTY — выключен или пунктов нет.
func jqlChecklist(field string) jqlFieldFn {
	return func(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
		if err := eqOnly(name, op, pos); err != nil {
			return "", nil, err
		}
		fs, err := store.LoadChecklistFields(ctx, c.q)
		if err != nil {
			return "", nil, err
		}
		var on []string
		var onArgs []any
		if f := fs[field]; f != nil {
			for _, p := range store.SortedKeys(f.Projects) {
				if f.Projects[p].Enabled {
					on, onArgs = append(on, "t.project = ?"), append(onArgs, p)
				}
			}
		}
		anyOn := "1 = 0"
		if len(on) > 0 {
			anyOn = "(" + strings.Join(on, " OR ") + ")"
		}
		pending := checklistPending(field)
		if op == "empty" || op == "not empty" {
			return emptyCond(op, "("+jqlNot(anyOn)+" OR "+jqlNot(checklistAny(field))+")"), onArgs, nil
		}
		return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
			switch strings.ToLower(v.s) {
			case "met":
				return "(" + anyOn + " AND " + jqlNot(pending) + ")", onArgs, nil
			case "unmet":
				return "(" + anyOn + " AND " + pending + ")", onArgs, nil
			}
			return "", nil, jqlErr(v.pos, "err.jql.checklist_state", name, v.s)
		})
	}
}

// «В списке field задачи есть неотмеченный обязательный пункт» и «в списке есть пункты». field — ключ поля из fields, его можно вставлять в текст запроса.
func checklistPending(field string) string {
	return `(jsonb_typeof(t.custom -> '` + field + `') = 'array' AND EXISTS (SELECT 1 FROM jsonb_array_elements(t.custom -> '` + field +
		`') j WHERE (j ->> 'required') = 'true' AND COALESCE(j ->> 'done', 'false') <> 'true'))`
}

func checklistAny(field string) string {
	return `(jsonb_typeof(t.custom -> '` + field + `') = 'array' AND jsonb_array_length(t.custom -> '` + field + `') > 0)`
}
