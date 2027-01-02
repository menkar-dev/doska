package issue

import (
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The steps that labels, custom fields and issue types share. A new dictionary takes them from here and keeps what only
// it does in its own x_write.go; a step that would need a flag for it belongs there too. A dictionary whose rows also
// answer to a key or aliases compares all its words, as typeWordsFree does. The order of refusals is part of the API:
// the golden files in internal/web/testdata hold it.

// The set functions keep the value when in is nil; after an error it is not to be used.
func setTo[T any](dst, in *T) {
	if in != nil {
		*dst = *in
	}
}

// what names the thing in a refusal.
func setName(dst, in *string, what i18n.Texter, most int) (err error) {
	if in != nil {
		*dst, err = CheckName(what, *in, most)
	}
	return err
}

func setColor(dst, in *string) (err error) {
	if in != nil {
		*dst, err = NormColor(*in)
	}
	return err
}

func setPos(dst, in *int) error {
	if in != nil && (*in < 0 || *in > 1_000_000) {
		return i18n.Invalid("err.field.pos")
	}
	setTo(dst, in)
	return nil
}

// The key of another row with that name, "" if none. names is name by key.
func nameOwner(names map[string]string, key, name string) string {
	for k, n := range names {
		if k != key && strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(name)) {
			return k
		}
	}
	return ""
}

// The named rows go first in that order, the others follow. An unknown or repeated key gives the error missing.
func reorder[S ~[]T, T any](rows S, keyOf func(T) string, keys []string, missing func(key string) error) (S, error) {
	left := slices.Clone(rows)
	next := make(S, 0, len(rows))
	for _, k := range keys {
		i := slices.IndexFunc(left, func(r T) bool { return keyOf(r) == k })
		if i < 0 {
			return nil, missing(k)
		}
		next = append(next, left[i])
		left = slices.Delete(left, i, i+1)
	}
	return append(next, left...), nil
}

func archiveEvent(was, now bool, archived, restored, changed i18n.M) i18n.M {
	switch {
	case was == now:
		return changed
	case now:
		return archived
	}
	return restored
}
