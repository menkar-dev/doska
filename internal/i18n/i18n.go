package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
)

// Каталог сообщений на язык лежит в <язык>.json рядом с этим файлом. Английский — источник ключей:
// русский обязан содержать тот же набор (TestI18nCatalogParity).

const LangEN = "en"

const LangRU = "ru"

const DefaultLng = LangEN

// Langs — поддерживаемые языки в порядке показа.
var Langs = []string{LangEN, LangRU}

//go:embed en.json ru.json
var catalogFS embed.FS

var Catalogs = loadCatalogs()

func loadCatalogs() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, l := range Langs {
		raw, err := catalogFS.ReadFile(l + ".json")
		if err != nil {
			panic("каталог сообщений " + l + ": " + err.Error())
		}
		m := map[string]string{}
		if err := json.Unmarshal(raw, &m); err != nil {
			panic("каталог сообщений " + l + ": " + err.Error())
		}
		out[l] = m
	}
	return out
}

func ValidLang(l string) bool { return l == LangEN || l == LangRU }

// TrMissing — крючок тестов: зовётся с ключом, которого нет ни в одном каталоге. В работе — nil.
var TrMissing func(key string)

// Tr — сообщение по ключу с запасными именами статусов: для JSON и текстов вне страниц.
// Страницы берут trWith с именами своего процесса.
func Tr(lang, key string, args ...any) string {
	var names Names
	if hasNameToken(RawTr(lang, key)) {
		names = FallbackNames(lang)
	}
	return TrWith(lang, key, names, args...)
}

// RawTr — строка каталога как есть, токены имён статусов не раскрыты.
func RawTr(lang, key string) string {
	s, ok := Catalogs[lang][key]
	if !ok {
		if s, ok = Catalogs[DefaultLng][key]; !ok {
			if TrMissing != nil {
				TrMissing(key)
			}
			return key
		}
	}
	return s
}

// TrWith — сообщение по ключу; names раскрываются в строке каталога ДО подстановки args через fmt.Sprintf
// (%s, %d): пользовательский аргумент с токеном не раскрывается, имя с «%» не ломает формат.
// Указатели на числа разыменовываются (nil — 0): шаблон передаёт поле как есть, и *int
// иначе печатался бы адресом памяти — обычным числом, которое не ловит ни %!, ни глаз.
func TrWith(lang, key string, names Names, args ...any) string {
	s := RawTr(lang, key)
	if len(args) == 0 {
		return names.Expand(s)
	}
	s = names.ExpandFmt(s)
	for i, a := range args {
		switch p := a.(type) {
		case *int:
			args[i] = derefInt(p)
		case *int64:
			if p == nil {
				args[i] = int64(0)
			} else {
				args[i] = *p
			}
		case *float64:
			if p == nil {
				args[i] = 0.0
			} else {
				args[i] = *p
			}
		}
	}
	return fmt.Sprintf(s, args...)
}

// pluralForm — категория множественного числа: en one/other, ru one/few/many.
func pluralForm(lang string, n int) string {
	if n < 0 {
		n = -n
	}
	if lang == LangRU {
		switch m10, m100 := n%10, n%100; {
		case m10 == 1 && m100 != 11:
			return "one"
		case m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14):
			return "few"
		}
		return "many"
	}
	if n == 1 {
		return "one"
	}
	return "other"
}

// TrnWith — сообщение по ключу key.<форма>, форма выбирается по n; n подставляется первым аргументом.
func TrnWith(lang, key string, names Names, n any, args ...any) string {
	var c int
	switch v := n.(type) {
	case int:
		c = v
	case int64:
		c = int(v)
	case *int:
		c = derefInt(v)
	}
	k := key + "." + pluralForm(lang, c)
	if _, ok := Catalogs[lang][k]; !ok {
		lang = DefaultLng
		k = key + "." + pluralForm(lang, c)
	}
	return TrWith(lang, k, names, append([]any{c}, args...)...)
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
