package extension

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
)

const (
	MaxSettings = 16
	MaxOptions  = 32
	// MaxValue bounds a text value and an option, in characters.
	MaxValue = 500
)

var settingKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// Title is what people see; a plain text in the manifest is kept under "".
type Title map[string]string

func (t Title) In(lang string) string {
	for _, l := range []string{lang, i18n.LangEN, ""} {
		if t[l] != "" {
			return t[l]
		}
	}
	return ""
}

// Setting is one value a project administrator fills in for the rule.
type Setting struct {
	Key      string
	Title    Title
	Type     string
	Options  []string // of a choice
	Default  any      // nil: none; a boolean always has one
	Required bool
}

// Value takes what a person or a test gave: the value as the rule gets it, or false when it is not of the type.
func (s Setting) Value(v any) (any, bool) {
	switch s.Type {
	case luaapi.SettingText:
		t, ok := v.(string)
		if !ok {
			return nil, false
		}
		t = printable(t, MaxValue+1)
		return t, t != "" && utf8.RuneCountInString(t) <= MaxValue
	case luaapi.SettingNumber:
		var n float64
		switch x := v.(type) {
		case float64:
			n = x
		case int64:
			n = float64(x)
		default:
			return nil, false
		}
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, false
		}
		// a whole number prints as "4", not "4.0"
		if n == math.Trunc(n) && math.Abs(n) < 1<<53 {
			return int64(n), true
		}
		return n, true
	case luaapi.SettingBoolean:
		b, ok := v.(bool)
		return b, ok
	case luaapi.SettingChoice:
		t, ok := v.(string)
		return t, ok && slices.Contains(s.Options, t)
	}
	return nil, false
}

// Display is a value as the pages and the history show it.
func Display(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// Effective is what the rule gets from the values stored for a project: a stored value that no longer fits the setting
// gives way to the default. missing is the first required setting left without a value.
func Effective(settings []Setting, stored map[string]any) (values map[string]any, missing string) {
	values = map[string]any{}
	for _, s := range settings {
		v, ok := s.Value(stored[s.Key])
		if !ok {
			v = s.Default
		}
		if v != nil {
			values[s.Key] = v
		} else if s.Required && missing == "" {
			missing = s.Key
		}
	}
	return values, missing
}

var settingKeys = []string{"key", "title", "type", "options", "default", "required"}

func parseSettings(raw json.RawMessage) ([]Setting, error) {
	if raw == nil {
		return nil, nil
	}
	var list []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, i18n.Invalid("err.ext.manifest", "settings")
	}
	if len(list) > MaxSettings {
		return nil, i18n.Invalid("err.ext.settings_many", MaxSettings)
	}
	var out []Setting
	seen := map[string]bool{}
	for _, m := range list {
		var s Setting
		if json.Unmarshal(m["key"], &s.Key) != nil || !settingKeyRe.MatchString(s.Key) || seen[s.Key] {
			return nil, i18n.Invalid("err.ext.manifest", "settings.key")
		}
		seen[s.Key] = true
		wrong := func(field string) error { return i18n.Invalid("err.ext.setting", s.Key, field) }
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if !slices.Contains(settingKeys, k) {
				return nil, i18n.Invalid("err.ext.setting_key", s.Key, printable(k, 40), strings.Join(settingKeys, ", "))
			}
		}
		if json.Unmarshal(m["type"], &s.Type) != nil || !slices.Contains(luaapi.SettingTypes, s.Type) {
			return nil, i18n.Invalid("err.ext.setting_type", s.Key, strings.Join(luaapi.SettingTypes, ", "))
		}
		if s.Title = parseTitle(m["title"]); s.Title == nil {
			return nil, wrong("title")
		}
		if v, ok := m["required"]; ok && json.Unmarshal(v, &s.Required) != nil {
			return nil, wrong("required")
		}
		options, has := m["options"]
		if has != (s.Type == luaapi.SettingChoice) {
			return nil, wrong("options")
		}
		if has {
			if json.Unmarshal(options, &s.Options) != nil || len(s.Options) == 0 || len(s.Options) > MaxOptions {
				return nil, wrong("options")
			}
			for i, o := range s.Options {
				if o == "" || o != printable(o, MaxValue) || slices.Contains(s.Options[:i], o) {
					return nil, wrong("options")
				}
			}
		}
		if s.Type == luaapi.SettingBoolean {
			s.Default = false
		}
		if v, ok := m["default"]; ok {
			var given any
			d := json.NewDecoder(bytes.NewReader(v))
			if d.Decode(&given) != nil {
				return nil, wrong("default")
			}
			if s.Default, ok = s.Value(given); !ok {
				return nil, wrong("default")
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// parseTitle takes a text, or texts by language with English among them; nil when it is neither.
func parseTitle(raw json.RawMessage) Title {
	var one string
	t := Title{}
	if json.Unmarshal(raw, &one) == nil {
		t[""] = one
	} else if json.Unmarshal(raw, &t) != nil || t[i18n.LangEN] == "" {
		return nil
	}
	for lang, text := range t {
		if lang != "" && !i18n.ValidLang(lang) {
			return nil
		}
		if t[lang] = printable(text, 80); t[lang] == "" {
			return nil
		}
	}
	return t
}
