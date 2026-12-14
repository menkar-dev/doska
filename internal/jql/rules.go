package jql

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/store"
)

// jqlChecklist — условие по списку: met (список включён и все обязательные пункты
// задачи отмечены, пустой список тоже met), unmet (включён и есть неотмеченный
// обязательный), IS EMPTY (список выключен в проекте задачи или пунктов нет).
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
		pending := c.d.ChecklistPending(field)
		if op == "empty" || op == "not empty" {
			return emptyCond(op, "("+jqlNot(anyOn)+" OR "+jqlNot(c.d.ChecklistAny(field))+")"), onArgs, nil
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
