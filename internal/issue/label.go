package issue

import (
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Ключ метки не меняется.

// Usage заполняют только чтения Labels и Label.
type Label struct {
	Key, Name, Color, Description string
	Usage                         int
}

type LabelsError struct {
	Missing  []string
	Existing []string
}

func (e *LabelsError) Error() string { return e.Text(i18n.LangEN) }

func (e *LabelsError) Text(lang string) string {
	ex := strings.Join(e.Existing, ", ")
	if ex == "" {
		ex = i18n.Tr(lang, "err.labels.none_yet")
	}
	return i18n.Tr(lang, "err.labels.missing", strings.Join(e.Missing, ", "), ex)
}

func (e *LabelsError) Code() string { return "err.labels.missing" }

func (e *LabelsError) Unwrap() error { return i18n.ErrInvalid }

type LabelInput struct {
	Key         string
	Name        *string
	Color       *string
	Description *string
	Author      string
}

func LabelSubject(key string) string { return "label:" + key }
