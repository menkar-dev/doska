package issue

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// CoercePatch разбирает приведение значений правки (число вместо строки и обратно) и возвращает
// родителя: реестр полей живёт выше хранилища, хук ставит store.
var CoercePatch func(map[string]json.RawMessage) *string

// StrictUnmarshal — JSON без неизвестных полей и без хвоста; отказ — invalid с понятным текстом.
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

// Patch — частичное изменение. nil — поле не трогаем. Обнулить оценку,
// ценность или часы — 0; срок — пустая строка.
type Patch struct {
	Type        *string   `json:"type"`
	FixVersion  *string   `json:"fix_version"`     // номер или имя версии проекта; "" или "none" — снять
	Sprint      *string   `json:"sprint"`          // номер, имя, active или next; "" или "backlog" — убрать из спринта
	Remaining   *float64  `json:"remaining_hours"` // остаток, ч; 0 — ничего не осталось; пустая строка — снять (считать от оценки)
	Title       *string   `json:"title"`
	Description *string   `json:"description"`
	Status      *string   `json:"status"`
	Project     *string   `json:"project"`
	Priority    *string   `json:"priority"`
	Assignee    *string   `json:"assignee"`
	Refs        *string   `json:"refs"`
	Tags        *[]string `json:"tags"`
	Due         *string   `json:"due"`
	Start       *string   `json:"start_date"` // YYYY-MM-DD, пустая строка — снять
	Points      *int      `json:"estimate"`
	Hours       *float64  `json:"estimate_hours"`
	Value       *int      `json:"value"`
	// Fields — отметки чеклистов: {"cf_dod": {"check": [id], "uncheck": [id]}}.
	Fields map[string]ChecklistOps `json:"fields"`
	// AckWarnings — подтверждение переходов с неотмеченными пунктами списков в режиме warn.
	AckWarnings bool   `json:"ack_warnings"`
	Author      string `json:"author"`
	Comment     string `json:"comment"` // ложится в журнал комментарием (причина блокировки и т. п.)
	Reason      string `json:"reason"`  // приписывается к событиям изменения полей, например «оценка агента»
	// IfUpdatedAt — updated_at, который видел клиент: если задачу с тех пор меняли, правка
	// отклоняется (ErrConflict), а не затирает чужую запись.
	IfUpdatedAt string `json:"if_updated_at"`
	// LeaveStarted — отмена добавления в спринт: начатая задача выходит без смены статуса. Только
	// из PlanInput.Undo; в JSON не читается.
	LeaveStarted bool `json:"-"`
	// CreateLabels — завести метки, которых ещё нет (см. NewTask).
	CreateLabels bool `json:"create_labels"`
	// Parent — новый родитель (номер или ключ), "" — снять. Разбирается в
	// UnmarshalJSON: число, строка и null приходят как удобно.
	Parent *string `json:"-"`
}

// UnmarshalJSON позволяет присылать priority числом и estimate/value строкой
// из форм — интерфейс и curl пишут как удобнее.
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
