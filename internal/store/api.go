package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// StrictUnmarshal — json.Unmarshal без неизвестных полей и без хвоста после
// значения; ошибка — понятная.
func StrictUnmarshal(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		err = i18n.Invalid("err.body.extra")
	}
	if err == nil {
		return nil
	}
	if errors.Is(err, i18n.ErrInvalid) {
		return err
	}
	if f, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return i18n.Invalid("err.body.unknown_field", f)
	}
	return i18n.Invalid("err.body.json", err)
}
