package issue

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Разбор ссылок на задачи и спринты: что считается ссылкой и какой отказ за какой ввод. Строки читает
// хранилище через RefReads и SprintRefReads.

// KeyRe — ключ задачи «TSK-12».
var KeyRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{1,9})-([0-9]+)$`)

// RefReads — чтения разбора ссылки на задачу.
type RefReads interface {
	// TaskBySeq — задача по префиксу проекта и номеру в нём.
	TaskBySeq(ctx context.Context, prefix string, seq int64) (id int64, found bool, err error)
	// TaskByOldKey — задача по прежнему ключу (до переноса или смены префикса).
	TaskByOldKey(ctx context.Context, key string) (id int64, found bool, err error)
}

// TrimRef — ссылка без пробелов и «#» в начале.
func TrimRef(ref string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "#"))
}

// NormKeyRef — ключ в том же виде, что в отказе для несуществующей задачи (TSK-012 → TSK-12).
func NormKeyRef(ref string) string {
	ref = TrimRef(ref)
	if m := KeyRe.FindStringSubmatch(ref); m != nil {
		if seq, err := strconv.ParseInt(m[2], 10, 64); err == nil {
			return strings.ToUpper(m[1]) + "-" + strconv.FormatInt(seq, 10)
		}
	}
	return strings.ToUpper(ref)
}

// ResolveRef — номер задачи по «12», «#12» или ключу «TSK-12» (в том числе прежнему).
func ResolveRef(ctx context.Context, q RefReads, ref string) (int64, error) {
	ref = TrimRef(ref)
	if ref == "" {
		return 0, i18n.Invalid("err.ref.empty")
	}
	if n, err := strconv.ParseInt(ref, 10, 64); err == nil {
		if n <= 0 {
			return 0, i18n.Invalid("err.ref.number", n)
		}
		return n, nil
	}
	m := KeyRe.FindStringSubmatch(ref)
	if m == nil {
		return 0, i18n.Invalid("err.ref.bad", ref)
	}
	// Ключ собирается из разобранного числа: TSK-012 — это TSK-12.
	seq, perr := strconv.ParseInt(m[2], 10, 64)
	if perr != nil || seq <= 0 {
		return 0, i18n.Invalid("err.ref.key_number", ref)
	}
	key := strings.ToUpper(m[1]) + "-" + strconv.FormatInt(seq, 10)
	id, found, err := q.TaskBySeq(ctx, strings.ToUpper(m[1]), seq)
	if err != nil || found {
		return id, err
	}
	id, found, err = q.TaskByOldKey(ctx, key)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, i18n.NotFound("err.nf.issue_key", key)
	}
	return id, nil
}

// ResolveAny — номер из значения JSON: число или строка (номер или ключ); nil и пустая строка — 0 (не задано).
// Ссылку-строку разбирает resolve.
func ResolveAny(v any, resolve func(ref string) (int64, error)) (int64, error) {
	switch x := v.(type) {
	case nil:
		return 0, nil
	case float64:
		if x != float64(int64(x)) || x < 0 {
			return 0, i18n.Invalid("err.ref.number_any", x)
		}
		return int64(x), nil
	case int64:
		return x, nil
	case int:
		return int64(x), nil
	case json.Number:
		return resolve(x.String())
	case string:
		if strings.TrimSpace(x) == "" {
			return 0, nil
		}
		return resolve(x)
	}
	return 0, i18n.Invalid("err.ref.type", v)
}

// SprintRefReads — чтения разбора ссылки на спринт.
type SprintRefReads interface {
	// ActiveSprint — идущий спринт.
	ActiveSprint(ctx context.Context) (id int64, state string, found bool, err error)
	// NextSprint — ближайший запланированный: по дате начала, без даты — в конце, затем по номеру.
	NextSprint(ctx context.Context) (id int64, state string, found bool, err error)
	SprintByID(ctx context.Context, id int64) (state string, found bool, err error)
	SprintByName(ctx context.Context, name string) (id int64, state string, found bool, err error)
	// OpenSprintNames — имена спринтов, кроме закрытых, по возрастанию номера.
	OpenSprintNames(ctx context.Context) []string
}

// ResolveSprint — спринт по номеру, имени или слову: "current" ("active") — идущий, "next" — ближайший
// запланированный. "", "0", "none", "-", "backlog" — вне спринта (nil). marked — "next", а запланированного
// нет: задача вне спринта с отметкой «следующий спринт».
func ResolveSprint(ctx context.Context, q SprintRefReads, ref string) (to *int64, marked bool, err error) {
	ref = strings.TrimSpace(ref)
	switch strings.ToLower(ref) {
	case "", "0", "none", "-", "backlog":
		return nil, false, nil
	}
	openNames := func() string { return OptStr(strings.Join(q.OpenSprintNames(ctx), ", ")) }
	var id int64
	var state string
	var found bool
	switch {
	case strings.EqualFold(ref, "active") || strings.EqualFold(ref, "current"):
		if id, state, found, err = q.ActiveSprint(ctx); err == nil && !found {
			return nil, false, i18n.Invalid("err.sprint.no_active", openNames())
		}
	case strings.EqualFold(ref, "next"):
		if id, state, found, err = q.NextSprint(ctx); err == nil && !found {
			return nil, true, nil
		}
	default:
		if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
			id = n
			state, found, err = q.SprintByID(ctx, n)
		} else {
			id, state, found, err = q.SprintByName(ctx, ref)
		}
		if err == nil && !found {
			return nil, false, i18n.Invalid("err.sprint.not_found_list", ref, openNames())
		}
	}
	if err != nil {
		return nil, false, err
	}
	if state == "closed" {
		return nil, false, i18n.Invalid("err.sprint.closed_add", id)
	}
	return &id, false, nil
}
