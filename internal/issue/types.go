package issue

import (
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// TaskType — тип задачи с подписью для интерфейса.
type TaskType struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Подписи типов — из каталога (ключи type.<ключ>), на языке по умолчанию: второго списка
// подписей в коде нет. Для языка запроса — TypeName.
var TaskTypes = func() []TaskType {
	keys := []string{"task", "bug", "story", "epic", "subtask"}
	out := make([]TaskType, len(keys))
	for i, k := range keys {
		out[i] = TaskType{k, i18n.Tr(i18n.DefaultLng, "type."+k)}
	}
	return out
}()

// TypeName — подпись типа на языке lang; незнакомый ключ возвращается как есть.
func TypeName(lang, t string) string {
	if !validType(t) {
		return t
	}
	return i18n.Tr(lang, "type."+t)
}

func validType(t string) bool {
	for _, x := range TaskTypes {
		if x.Key == t {
			return true
		}
	}
	return false
}

// NormType принимает ключ типа и русские подписи. Пусто — пусто: решает вызывающий.
func NormType(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "":
		return "", nil
	case "задача", "issue":
		return "task", nil
	case "баг", "ошибка", "defect":
		return "bug", nil
	case "история", "user story", "userstory":
		return "story", nil
	case "эпик":
		return "epic", nil
	case "подзадача", "sub-task", "sub_task":
		return "subtask", nil
	}
	if validType(v) {
		return v, nil
	}
	return "", i18n.Invalid("err.type.unknown", v)
}
