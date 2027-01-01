package i18n

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Translated when answering, not when created. Class sets the HTTP status and prefix; nil means no class.
type MsgError struct {
	Class error
	Key   string
	Args  []any
}

type Localized interface {
	error
	Text(lang string) string
	Code() string
}

type Texter interface{ Text(lang string) string }

// A struct rather than a string, so a bare literal does not compile; an AST test checks Key("err.…").
type K struct{ Key string }

func Key(s string) K { return K{s} }

func (k K) Text(lang string) string { return Tr(lang, k.Key) }

// expanded along with the outer one
type M struct {
	Key  string
	Args []any
}

func (m M) Text(lang string) string { return MsgText(lang, m.Key, m.Args) }

var classKeys = map[error]string{
	ErrInvalid:   "err.class.invalid",
	ErrNotFound:  "err.class.not_found",
	ErrConflict:  "err.class.conflict",
	ErrForbidden: "err.class.forbidden",
}

func NewMsg(class error, key string, a []any) *MsgError {
	return &MsgError{Class: class, Key: key, Args: a}
}

func Invalid(key string, a ...any) error { return NewMsg(ErrInvalid, key, a) }

func NotFound(key string, a ...any) error { return NewMsg(ErrNotFound, key, a) }

func Conflict(key string, a ...any) error { return NewMsg(ErrConflict, key, a) }

func Forbidden(key string, a ...any) error { return NewMsg(ErrForbidden, key, a) }

// texter arguments are expanded into the same language
func MsgText(lang, key string, args []any) string {
	out := make([]any, len(args))
	for i, a := range args {
		if t, ok := a.(Texter); ok {
			a = t.Text(lang)
		}
		out[i] = a
	}
	if sep, ok := joinSeps[key]; ok {
		parts := make([]string, len(out))
		for i, a := range out {
			parts[i], _ = a.(string)
		}
		return strings.Join(parts, sep)
	}
	return Tr(lang, key, out...)
}

func (e *MsgError) Text(lang string) string {
	body := MsgText(lang, e.Key, e.Args)
	if ck, ok := classKeys[e.Class]; ok {
		return Tr(lang, ck) + ": " + body
	}
	return body
}

// clients and tests compare it, not the text
func (e *MsgError) Code() string { return e.Key }

func (e *MsgError) Error() string { return e.Text(LangEN) }

func (e *MsgError) Is(target error) bool { return e.Class != nil && target == e.Class }

// without a second class prefix
func Nested(err error) any {
	var me *MsgError
	if errors.As(err, &me) && me.Class == ErrInvalid {
		return M{me.Key, me.Args}
	}
	var l Localized
	if errors.As(err, &l) {
		return l
	}
	return err
}

// foreign errors stay as they are, except internal ones (Internal)
func ErrText(lang string, err error) string {
	var l Localized
	if errors.As(err, &l) {
		return l.Text(lang)
	}
	if Internal(err) {
		return Tr(lang, "err.internal")
	}
	return err.Error()
}

// no catalogue message: the text (SQL, paths) only goes to the log
func Internal(err error) bool {
	var l Localized
	// a refusal to the client, not a failure: the text is safe and needed
	var big *http.MaxBytesError
	return ErrCode(err) == http.StatusInternalServerError && !errors.As(err, &l) && !errors.As(err, &big)
}

// the client went away; an expired server deadline does not count
func Abandoned(ctx context.Context, err error) bool {
	return errors.Is(err, context.Canceled) && errors.Is(ctx.Err(), context.Canceled)
}

func ErrKey(err error) string {
	var l Localized
	if errors.As(err, &l) {
		return l.Code()
	}
	return "err.internal"
}

// Half of the CSRF guard: a browser sends text/plain cross-site without preflight, application/json it does not.
var ErrUnsupportedMedia = &MsgError{Key: "err.body.media"}

func ErrCode(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrConflict):
		return http.StatusConflict
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, ErrUnsupportedMedia):
		return http.StatusUnsupportedMediaType
	case errors.Is(err, ErrInvalid):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}
