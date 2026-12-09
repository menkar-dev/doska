package main

import (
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

// localized — ошибка, умеющая говорить на языке запроса.
type localized interface {
	error
	Text(lang string) string
	Code() string
}

// texter — аргумент сообщения, который сам превращается в текст на языке запроса.
type texter interface{ Text(lang string) string }

// K — ссылка на ключ каталога, передаваемая аргументом другого сообщения.
type K string

// Text — строка каталога.
func (k K) Text(lang string) string { return tr(lang, string(k)) }

// M — вложенное сообщение: ключ с аргументами, раскрывается вместе с внешним.
type M struct {
	Key  string
	Args []any
}

// Text — сообщение на языке lang.
func (m M) Text(lang string) string { return msgText(lang, m.Key, m.Args) }

var classKeys = map[error]string{
	ErrInvalid:   "err.class.invalid",
	ErrNotFound:  "err.class.not_found",
	ErrConflict:  "err.class.conflict",
	ErrForbidden: "err.class.forbidden",
}

func newMsg(class error, key string, a []any) *MsgError {
	return &MsgError{Class: class, Key: key, Args: a}
}

func invalid(key string, a ...any) error   { return newMsg(ErrInvalid, key, a) }
func notFound(key string, a ...any) error  { return newMsg(ErrNotFound, key, a) }
func conflict(key string, a ...any) error  { return newMsg(ErrConflict, key, a) }
func forbidden(key string, a ...any) error { return newMsg(ErrForbidden, key, a) }

// msgText — сообщение по ключу; аргументы-texter раскрываются в тот же язык.
func msgText(lang, key string, args []any) string {
	out := make([]any, len(args))
	for i, a := range args {
		if t, ok := a.(texter); ok {
			a = t.Text(lang)
		}
		out[i] = a
	}
	return tr(lang, key, out...)
}

// Text — сообщение на языке lang с префиксом класса.
func (e *MsgError) Text(lang string) string {
	body := msgText(lang, e.Key, e.Args)
	if ck, ok := classKeys[e.Class]; ok {
		return tr(lang, ck) + ": " + body
	}
	return body
}

// Code — ключ каталога: клиенты и тесты сверяют его, а не текст.
func (e *MsgError) Code() string { return e.Key }

func (e *MsgError) Error() string { return e.Text(langEN) }

func (e *MsgError) Is(target error) bool { return e.Class != nil && target == e.Class }

// errText — текст ошибки на языке запроса; чужие ошибки остаются как есть.
func errText(lang string, err error) string {
	var l localized
	if errors.As(err, &l) {
		return l.Text(lang)
	}
	return err.Error()
}

// errKey — код ошибки: ключ каталога или err.internal.
func errKey(err error) string {
	var l localized
	if errors.As(err, &l) {
		return l.Code()
	}
	return "err.internal"
}

// apiLang — язык ответа API: кука tb_lang (интерфейс), затем Accept-Language (REST), иначе английский.
func apiLang(r *http.Request) string {
	if ck, err := r.Cookie(langCookie); err == nil && validLang(ck.Value) {
		return ck.Value
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		switch {
		case tag == langRU || strings.HasPrefix(tag, langRU+"-"):
			return langRU
		case tag == langEN || strings.HasPrefix(tag, langEN+"-"):
			return langEN
		}
	}
	return defaultLng
}

// writeKey — JSON-отказ без типизированной ошибки: статус, текст по ключу и сам ключ.
func writeKey(w http.ResponseWriter, r *http.Request, status int, key string, a ...any) {
	writeJSON(w, status, map[string]any{"error": msgText(apiLang(r), key, a), "code": key})
}
