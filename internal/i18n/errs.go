package i18n

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// MsgError — ошибка с ключом каталога: текст на языке запроса собирается при ответе,
// а не при создании. Class (ErrInvalid, ErrNotFound, ErrConflict, ErrForbidden) задаёт
// HTTP-класс и префикс; nil — сообщение без класса.
type MsgError struct {
	Class error
	Key   string
	Args  []any
}

// Localized — ошибка, умеющая говорить на языке запроса.
type Localized interface {
	error
	Text(lang string) string
	Code() string
}

// Texter — аргумент сообщения, который сам превращается в текст на языке запроса.
type Texter interface{ Text(lang string) string }

// K — ссылка на ключ каталога, передаваемая аргументом другого сообщения. Структура, а не
// строка: голый литерал на её месте не компилируется, только Key("err.…") — его проверяет AST-тест.
type K struct{ Key string }

// Key — K по ключу каталога.
func Key(s string) K { return K{s} }

// Text — строка каталога.
func (k K) Text(lang string) string { return Tr(lang, k.Key) }

// M — вложенное сообщение: ключ с аргументами, раскрывается вместе с внешним.
type M struct {
	Key  string
	Args []any
}

// Text — сообщение на языке lang.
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

// MsgText — сообщение по ключу; аргументы-texter раскрываются в тот же язык.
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

// Text — сообщение на языке lang с префиксом класса.
func (e *MsgError) Text(lang string) string {
	body := MsgText(lang, e.Key, e.Args)
	if ck, ok := classKeys[e.Class]; ok {
		return Tr(lang, ck) + ": " + body
	}
	return body
}

// Code — ключ каталога: клиенты и тесты сверяют его, а не текст.
func (e *MsgError) Code() string { return e.Key }

func (e *MsgError) Error() string { return e.Text(LangEN) }

func (e *MsgError) Is(target error) bool { return e.Class != nil && target == e.Class }

// Nested — ошибка как аргумент другого сообщения: без второго префикса класса.
func Nested(err error) any {
	var me *MsgError
	if errors.As(err, &me) && me.Class == ErrInvalid {
		return M{me.Key, me.Args} // внешнее сообщение и так invalid: без второго префикса
	}
	var l Localized
	if errors.As(err, &l) {
		return l
	}
	return err
}

// ErrText — текст ошибки на языке запроса; чужие ошибки остаются как есть, кроме внутренних (Internal).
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

// Internal — ошибка 500 без сообщения каталога: её текст (SQL, пути) идёт только в журнал.
func Internal(err error) bool {
	var l Localized
	// Превышение размера тела — отказ клиенту, а не сбой: его текст безопасен и нужен.
	var big *http.MaxBytesError
	return ErrCode(err) == http.StatusInternalServerError && !errors.As(err, &l) && !errors.As(err, &big)
}

// Abandoned — запрос оборвал клиент: это не сбой. Истёкший срок сервера сюда не входит.
func Abandoned(ctx context.Context, err error) bool {
	return errors.Is(err, context.Canceled) && errors.Is(ctx.Err(), context.Canceled)
}

// ErrKey — код ошибки: ключ каталога или err.internal.
func ErrKey(err error) string {
	var l Localized
	if errors.As(err, &l) {
		return l.Code()
	}
	return "err.internal"
}

// ErrUnsupportedMedia — тело записи не JSON. Отказ здесь — половина защиты
// от CSRF: text/plain браузер шлёт с чужого сайта без preflight, а
// application/json — нет.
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
