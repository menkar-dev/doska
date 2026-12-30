package issue

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Реестр полей живёт выше хранилища, хук ставит store.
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

// nil — поле не трогаем; обнулить оценку, ценность или часы — 0, срок — пустая строка.
type Patch struct {
	Type        *string                 `json:"type"`
	FixVersion  *string                 `json:"fix_version"`     // "" или "none" — снять
	Sprint      *string                 `json:"sprint"`          // "" или "backlog" — убрать из спринта
	Remaining   *float64                `json:"remaining_hours"` // ч; 0 — ничего не осталось; пустая строка — снять (считать от оценки)
	Title       *string                 `json:"title"`
	Description *string                 `json:"description"`
	Status      *string                 `json:"status"`
	Project     *string                 `json:"project"`
	Priority    *string                 `json:"priority"`
	Assignee    *string                 `json:"assignee"`
	Refs        *string                 `json:"refs"`
	Tags        *[]string               `json:"tags"`
	Due         *string                 `json:"due"`
	Start       *string                 `json:"start_date"` // пустая строка — снять
	Points      *int                    `json:"estimate"`
	Hours       *float64                `json:"estimate_hours"`
	Value       *int                    `json:"value"`
	Fields      map[string]ChecklistOps `json:"fields"`
	// Подтверждение переходов в режиме warn.
	AckWarnings bool   `json:"ack_warnings"`
	Author      string `json:"author"`
	Comment     string `json:"comment"`
	Reason      string `json:"reason"` // приписывается к событиям изменения полей
	// Задачу с тех пор меняли — ErrConflict.
	IfUpdatedAt string `json:"if_updated_at"`
	// Отмена добавления в спринт: начатая задача выходит без смены статуса. Только из PlanInput.Undo.
	LeaveStarted bool `json:"-"`
	// The sprint is the draft this issue waited in, now planned: the move is decided as from "next", and the row is
	// written only if the status changes with it.
	fromDraft    bool
	CreateLabels bool `json:"create_labels"`
	// "" — снять.
	Parent *string `json:"-"`
}

// Принимает priority числом и estimate/value строкой: так присылают формы и curl.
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
	fixed, _ := json.Marshal(raw)
	var pp plain
	if err := StrictUnmarshal(fixed, &pp); err != nil {
		return err
	}
	*p = Patch(pp)
	p.Parent = parent
	return nil
}
