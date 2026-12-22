package issue

import (
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Метки: справочник тегов задач. Ключ не меняется, поэтому задачи остаются со своей меткой.

// Label — метка справочника. Модель домена, JSON-тегов нет: форма наружу — DTO сервиса. Usage — сколько задач
// её несут; заполняют только чтения Labels и Label.
type Label struct {
	Key, Name, Color, Description string
	Usage                         int
}

// LabelsError — у задачи метки, которых нет. Клиенту — что предложить создать.
type LabelsError struct {
	Missing  []string
	Existing []string
	// Fixed — пишущий новых меток не создаёт (видит не все проекты): подсказка про create_labels ему не нужна.
	Fixed bool
}

func (e *LabelsError) Error() string { return e.Text(i18n.LangEN) }

// Text — каких меток нет и что есть, на языке запроса.
func (e *LabelsError) Text(lang string) string {
	ex := strings.Join(e.Existing, ", ")
	if ex == "" {
		ex = i18n.Tr(lang, "err.labels.none_yet")
	}
	if e.Fixed {
		return i18n.Tr(lang, "err.labels.missing_fixed", strings.Join(e.Missing, ", "), ex)
	}
	return i18n.Tr(lang, "err.labels.missing", strings.Join(e.Missing, ", "), ex)
}

func (e *LabelsError) Code() string { return "err.labels.missing" }

func (e *LabelsError) Unwrap() error { return i18n.ErrInvalid }

// LabelInput — создание и правка метки; nil-поля не трогаются.
type LabelInput struct {
	Key         string
	Name        *string
	Color       *string
	Description *string
	Author      string
}

// LabelSubject — адресат записи журнала настроек о метке.
func LabelSubject(key string) string { return "label:" + key }
