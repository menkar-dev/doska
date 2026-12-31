package issue

import (
	"context"
	"encoding/json"
	"testing"
)

func TestEmptyListIsNoValue(t *testing.T) {
	d := FieldDef{Key: "cf_areas", Type: TypeMultiselect}
	for _, raw := range []string{"[]", "[ ]", "null"} {
		got, err := CheckFieldValue(context.Background(), nil, "a", d, json.RawMessage(raw), nil)
		if err != nil || got != nil {
			t.Errorf("%q: %s %v", raw, got, err)
		}
	}
}
