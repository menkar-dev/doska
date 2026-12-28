package store

import (
	"context"
	"html/template"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// У эпика нет родителя, у subtask нет детей и её родитель — не эпик. Номер ключа не переиспользуется; прежний остаётся в task_keys.

type TaskType = issue.TaskType

var TaskTypes = issue.TaskTypes

func TypeNameLang(lang, t string) string { return issue.TypeName(lang, t) }

func NormType(v string) (string, error) { return issue.NormType(v) }

// Содержимое SVG рисуется белым поверх плашки.
type typeStyleRow struct{ Color, Body string }

var typeStyle = map[string]typeStyleRow{
	"task":    {"#3d7be6", `<path d="M4 5h6M4 7.5h6M4 10h3.5" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/>`},
	"bug":     {"#d9443a", `<circle cx="7" cy="7" r="3.2" fill="#fff"/>`},
	"story":   {"#2f9e6a", `<path d="M4.5 3.5h5v7.5L7 9.2l-2.5 1.8z" fill="#fff"/>`},
	"epic":    {"#8146d8", `<path d="M8 2.5 4 8h3l-1 3.5L10 6H7z" fill="#fff"/>`},
	"subtask": {"#3b93cf", `<rect x="3" y="3" width="5" height="5" rx="1" fill="none" stroke="#fff" stroke-width="1.3"/><rect x="6" y="6" width="5" height="5" rx="1" fill="#fff"/>`},
}

func typeStyleOf(t string) typeStyleRow {
	if st, ok := typeStyle[t]; ok {
		return st
	}
	return typeStyle["task"]
}

func TypeColor(t string) string { return typeStyleOf(t).Color }

// Содержимое из таблицы, не из ввода: HTML доверенный.
func TypeIcon(t string) template.HTML {
	return template.HTML(`<svg viewBox="0 0 14 14" aria-hidden="true"><rect width="14" height="14" rx="3"/>` + typeStyleOf(t).Body + `</svg>`)
}

func TypeLabel(t string) string { return TypeNameLang(i18n.DefaultLng, t) }

var reKey = issue.KeyRe

func taskKey(prefix string, seq *int64) string {
	if prefix == "" || seq == nil {
		return ""
	}
	return prefix + "-" + strconv.FormatInt(*seq, 10)
}

const labelMax = 60

// По рунам.
func ShortTitle(t string) string {
	r := []rune(strings.TrimSpace(t))
	if len(r) <= labelMax {
		return string(r)
	}
	return strings.TrimSpace(string(r[:labelMax-1])) + "…"
}

// Номер голым остаётся, только если задачи уже нет.
func taskLabel(ctx context.Context, q Querier, id int64) string {
	key, title, ok := TaskInfo(ctx, q, id)
	if !ok {
		return "#" + strconv.FormatInt(id, 10)
	}
	if key == "" {
		key = "#" + strconv.FormatInt(id, 10)
	}
	return key + " «" + ShortTitle(title) + "»"
}

func labelList(ctx context.Context, q Querier, ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = taskLabel(ctx, q, id)
	}
	return strings.Join(parts, ", ")
}

func ResolveRef(ctx context.Context, q Querier, ref string) (int64, error) {
	return issue.ResolveRef(ctx, refReads(q), ref)
}

func (s *Store) Resolve(ctx context.Context, ref string) (int64, error) {
	return issue.ResolveVisible(ctx, s.taskRepo(), ref, func(p string) bool { return canSee(ctx, p) })
}

// TSK-012 → TSK-12
func NormKeyRef(ref string) string { return issue.NormKeyRef(ref) }

func (s *Store) ResolveAny(ctx context.Context, v any) (int64, error) {
	return issue.ResolveAny(v, func(ref string) (int64, error) { return s.Resolve(ctx, ref) })
}
