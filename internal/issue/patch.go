package issue

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The field registry lives above the store, which sets this hook.
var CoercePatch func(map[string]json.RawMessage) *string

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

// nil leaves a field alone; 0 clears points, value or hours, "" clears a date.
type Patch struct {
	Type        *string                 `json:"type"`
	FixVersion  *string                 `json:"fix_version"`     // "" or "none" clears it
	Sprint      *string                 `json:"sprint"`          // "" or "backlog" removes from the sprint
	Remaining   *float64                `json:"remaining_hours"` // hours; 0: nothing left; "" falls back to the estimate
	Title       *string                 `json:"title"`
	Description *string                 `json:"description"`
	Status      *string                 `json:"status"`
	Project     *string                 `json:"project"`
	Priority    *string                 `json:"priority"`
	Assignee    *string                 `json:"assignee"`
	Refs        *string                 `json:"refs"`
	Tags        *[]string               `json:"tags"`
	Due         *string                 `json:"due"`
	Start       *string                 `json:"start_date"` // "" clears it
	Points      *int                    `json:"estimate"`
	Hours       *float64                `json:"estimate_hours"`
	Value       *int                    `json:"value"`
	Fields      map[string]ChecklistOps `json:"fields"`
	// the custom values of "fields": all but DoR and DoD, which hold operations
	Values map[string]json.RawMessage `json:"-"`
	// Confirms transitions in warn mode.
	AckWarnings bool   `json:"ack_warnings"`
	Author      string `json:"author"`
	Comment     string `json:"comment"`
	Reason      string `json:"reason"` // appended to the events of field changes
	// ErrConflict if the issue changed since then.
	IfUpdatedAt  string `json:"if_updated_at"`
	CreateLabels bool   `json:"create_labels"`
	// "" removes it.
	Parent *string `json:"-"`
}

// Also takes priority as a number and estimate or value as a string, as forms and curl send them.
func (p *Patch) UnmarshalJSON(b []byte) error {
	type plain Patch
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if CoercePatch == nil {
		panic("issue.CoercePatch не задан: хук ставит store.init")
	}
	parent := CoercePatch(raw)
	values := splitValues(raw)
	fixed, _ := json.Marshal(raw)
	var pp plain
	if err := StrictUnmarshal(fixed, &pp); err != nil {
		return err
	}
	*p = Patch(pp)
	p.Parent = parent
	p.Values = values
	return nil
}

func splitValues(raw map[string]json.RawMessage) map[string]json.RawMessage {
	var all map[string]json.RawMessage
	if json.Unmarshal(raw["fields"], &all) != nil {
		return nil // StrictUnmarshal words the refusal
	}
	ops, values := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	for k, v := range all {
		if k == FieldDoR || k == FieldDoD {
			ops[k] = v
		} else {
			values[k] = v
		}
	}
	if len(values) == 0 {
		return nil
	}
	b, _ := json.Marshal(ops)
	raw["fields"] = b
	if len(ops) == 0 {
		delete(raw, "fields")
	}
	return values
}
