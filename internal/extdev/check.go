package extdev

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/luaapi"
)

// check holds a value of a test against the description of the API, so that a typo does not pass in silence.
func check(v any, typ, at string) error {
	wrong := func() error { return fmt.Errorf("%s must be %s", at, typ) }
	if elem, ok := strings.CutSuffix(typ, "[]"); ok {
		if m, ok := v.(map[string]any); ok && len(m) == 0 {
			return nil
		}
		list, ok := v.([]any)
		if !ok {
			return wrong()
		}
		for i, e := range list {
			if err := check(e, elem, fmt.Sprintf("%s[%d]", at, i+1)); err != nil {
				return err
			}
		}
		return nil
	}
	switch {
	case typ == "string":
		if _, ok := v.(string); !ok {
			return wrong()
		}
	case typ == "boolean":
		if _, ok := v.(bool); !ok {
			return wrong()
		}
	case typ == "integer":
		if _, ok := v.(int64); !ok {
			return wrong()
		}
	case typ == "number":
		switch v.(type) {
		case int64, float64:
		default:
			return wrong()
		}
	case strings.HasPrefix(typ, `"`):
		s, ok := v.(string)
		if !ok || !slices.Contains(strings.Split(typ, "|"), `"`+s+`"`) {
			return wrong()
		}
	case strings.HasPrefix(typ, "table<string,"):
		if _, ok := v.(map[string]any); !ok {
			return wrong()
		}
	case strings.Contains(typ, "|"):
		for _, one := range strings.Split(typ, "|") {
			err := check(v, one, at)
			if _, table := v.(map[string]any); err == nil || table && strings.Contains(one, ".") {
				return err
			}
		}
		return wrong()
	default:
		c, ok := luaapi.Find(typ)
		m, isMap := v.(map[string]any)
		if !ok || !isMap {
			return wrong()
		}
		for _, k := range slices.Sorted(maps.Keys(m)) {
			i := slices.IndexFunc(c.Fields, func(f luaapi.Field) bool { return f.Name == k })
			if i < 0 {
				return fmt.Errorf("%s has no field %q", at, k)
			}
			if err := check(m[k], c.Fields[i].Type, at+"."+k); err != nil {
				return err
			}
		}
	}
	return nil
}
