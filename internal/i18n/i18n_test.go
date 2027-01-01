package i18n

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// иначе язык молча теряет строки
func TestI18nCatalogParity(t *testing.T) {
	en, ru := Catalogs[LangEN], Catalogs[LangRU]
	// формы множественного числа у языков свои
	plural := regexp.MustCompile(`\.(one|few|many|other)$`)
	verb := regexp.MustCompile(`%[a-zA-Z]`)
	isPlural := func(m map[string]string, k string) bool {
		if !plural.MatchString(k) {
			return false
		}
		base := plural.ReplaceAllString(k, "")
		_, one := m[base+".one"]
		_, other := m[base+".other"]
		_, few := m[base+".few"]
		return one && (other || few)
	}
	for k, v := range en {
		if isPlural(en, k) {
			base := plural.ReplaceAllString(k, "")
			for _, l := range []string{"one", "other"} {
				if _, ok := en[base+"."+l]; !ok {
					t.Errorf("en: у %q нет формы %s", base, l)
				}
			}
			for _, l := range []string{"one", "few", "many"} {
				rv, ok := ru[base+"."+l]
				if !ok {
					t.Errorf("ru: у %q нет формы %s", base, l)
				} else if len(verb.FindAllString(v, -1)) != len(verb.FindAllString(rv, -1)) {
					t.Errorf("%q: число подстановок в en и ru разное", base)
				}
			}
			continue
		}
		if _, ok := ru[k]; !ok {
			t.Errorf("ключа %q нет в ru.json", k)
		}
	}
	for k, v := range ru {
		if isPlural(ru, k) {
			if _, ok := en[plural.ReplaceAllString(k, "")+".one"]; !ok {
				t.Errorf("ключа %q нет в en.json", k)
			}
			continue
		}
		e, ok := en[k]
		if !ok {
			t.Errorf("ключа %q нет в en.json", k)
			continue
		}
		if len(verb.FindAllString(e, -1)) != len(verb.FindAllString(v, -1)) {
			t.Errorf("%q: число подстановок в en и ru разное", k)
		}
		if Cyrillic.MatchString(e) {
			t.Errorf("%q: кириллица в английском каталоге", k)
		}
	}
}

// Kazakh has the plural forms of English, so its keys are the same one to one
func TestKazakhCatalogParity(t *testing.T) {
	en, kk := Catalogs[LangEN], Catalogs[LangKK]
	token := regexp.MustCompile(`%(?:\[\d+\])?[a-zA-Z%]|\{[a-z]+:[a-z:]+\}`)
	for k, v := range en {
		got, ok := kk[k]
		if !ok {
			t.Errorf("%q is not in kk.json", k)
			continue
		}
		verbs := func(s string) (v, names []string) {
			for _, x := range token.FindAllString(s, -1) {
				if x[0] == '%' {
					v = append(v, x)
				} else {
					names = append(names, x)
				}
			}
			slices.Sort(names)
			return v, names
		}
		ev, in := verbs(v)
		kv, kn := verbs(got)
		if !slices.Equal(ev, kv) || !slices.Equal(in, kn) {
			t.Errorf("%q: %q and %q differ in what is put in", k, v, got)
		}
	}
	for k := range kk {
		if _, ok := en[k]; !ok {
			t.Errorf("%q of kk.json is not in en.json", k)
		}
	}
}

// указатель печатается числом, а не адресом памяти
func TestTrDereferencesPointers(t *testing.T) {
	n := 7
	var none *int
	if got := TrnWith(LangEN, "fld.days_left", nil, &n); !strings.Contains(got, "7") || strings.Contains(got, "%!") {
		t.Errorf("*int: %q", got)
	}
	if got := TrnWith(LangEN, "fld.days_left", nil, none); !strings.Contains(got, "0") {
		t.Errorf("nil *int: %q", got)
	}
}

// так же, как он подписан в подсказках
func TestUnknownLabelNamesTheMenuItem(t *testing.T) {
	for lang, m := range Catalogs {
		item, _, _ := strings.Cut(m["hint.create_label"], " «")
		if item == "" || !strings.Contains(m["js.command.unknown_label"], "«"+item+"»") {
			t.Errorf("%s: в %q нет пункта %q", lang, m["js.command.unknown_label"], item)
		}
	}
}
