package store

import (
	"context"
	"html/template"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/issue"
)

// An epic has no parent, a subtask has no children and its parent is not an epic. Key numbers are never reused.

type TaskType = issue.TaskType

// TypeColor and TypeIcon draw a row of the dictionary; a row without them gets the color of a task and its initial.
func TypeColor(t issue.TaskType) string {
	if t.Color != "" {
		return t.Color
	}
	return issue.StandardTypes[0].Color
}

// The body was checked when it was written: the HTML is trusted.
func TypeIcon(t issue.TaskType) template.HTML {
	body := t.Icon
	if body == "" {
		r, _ := utf8.DecodeRuneInString(t.Label)
		body = `<text x="7" y="10" text-anchor="middle" font-size="9" font-weight="700" fill="#fff">` +
			template.HTMLEscapeString(strings.ToUpper(string(r))) + `</text>`
	}
	return template.HTML(`<svg viewBox="0 0 14 14" aria-hidden="true"><rect width="14" height="14" rx="3"/>` + body + `</svg>`)
}

var reKey = issue.KeyRe

func taskKey(prefix string, seq *int64) string {
	if prefix == "" || seq == nil {
		return ""
	}
	return prefix + "-" + strconv.FormatInt(*seq, 10)
}

const labelMax = 60

// By runes.
func ShortTitle(t string) string {
	r := []rune(strings.TrimSpace(t))
	if len(r) <= labelMax {
		return string(r)
	}
	return strings.TrimSpace(string(r[:labelMax-1])) + "…"
}

// The bare number is left only when the issue is gone.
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

func NormKeyRef(ref string) string { return issue.NormKeyRef(ref) }

func (s *Store) ResolveAny(ctx context.Context, v any) (int64, error) {
	return issue.ResolveAny(v, func(ref string) (int64, error) { return s.Resolve(ctx, ref) })
}
