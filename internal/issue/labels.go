package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Метки: справочник тегов задач. Ключ не меняется, поэтому задачи остаются со своей меткой.

// LabelsError — у задачи метки, которых нет. Клиенту — что предложить создать.
type LabelsError struct {
	Missing  []string
	Existing []string
}

func (e *LabelsError) Error() string { return e.Text(i18n.LangEN) }

// Text — каких меток нет и что есть, на языке запроса.
func (e *LabelsError) Text(lang string) string {
	ex := strings.Join(e.Existing, ", ")
	if ex == "" {
		ex = i18n.Tr(lang, "err.labels.none_yet")
	}
	return i18n.Tr(lang, "err.labels.missing", strings.Join(e.Missing, ", "), ex)
}

func (e *LabelsError) Code() string { return "err.labels.missing" }

func (e *LabelsError) Unwrap() error { return i18n.ErrInvalid }

// LabelInput — создание и правка метки; nil-поля не трогаются.
type LabelInput struct {
	Key         string  `json:"key"`
	Name        *string `json:"name"`
	Color       *string `json:"color"`
	Description *string `json:"description"`
	Author      string  `json:"author"`
}

// LabelRow — строка справочника меток.
type LabelRow struct{ Key, Name, Color, Description string }

// LabelReads — чтения сценариев меток.
type LabelReads interface {
	// LabelRow — метка; found == false, если её нет.
	LabelRow(ctx context.Context, key string) (row LabelRow, found bool, err error)
	// LabelKeys — ключи всех меток по возрастанию.
	LabelKeys(ctx context.Context) ([]string, error)
	// LabelNames — ключ и имя каждой метки: имя занято без учёта регистра (в Go: lower() SQLite понимает
	// только ASCII, а имена у нас русские).
	LabelNames(ctx context.Context) ([]LabelRow, error)
	// LabelTasks — задачи с меткой: archived=false — живых проектов, true — архивных.
	LabelTasks(ctx context.Context, key string, archived bool) ([]int64, error)
}

// LabelWrites — записи сценариев меток.
type LabelWrites interface {
	InsertLabel(ctx context.Context, key, name, color, description string) error
	// InsertQuickLabel заводит метку «на лету» из правки задачи: имя равно ключу.
	InsertQuickLabel(ctx context.Context, key string) error
	SaveLabel(ctx context.Context, key, name, color, description string) error
	// Retag заменяет на задаче метку from на into; RemoveTag снимает метку.
	Retag(ctx context.Context, task int64, from, into string) error
	RemoveTag(ctx context.Context, task int64, tag string) error
	RemoveLabel(ctx context.Context, key string) error
}

// LabelSubject — адресат записи журнала настроек о метке.
func LabelSubject(key string) string { return "label:" + key }

func labelNameTaken(ctx context.Context, q LabelReads, name, exceptKey string) (bool, error) {
	rows, err := q.LabelNames(ctx)
	if err != nil {
		return false, err
	}
	for _, l := range rows {
		if l.Key != exceptKey && strings.EqualFold(strings.TrimSpace(l.Name), strings.TrimSpace(name)) {
			return true, nil
		}
	}
	return false, nil
}

// EnsureLabels проверяет, что метки есть; create — заводит недостающие.
func EnsureLabels(ctx context.Context, tx interface {
	LabelReads
	LabelWrites
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}, tags []string, create bool, author string) error {
	var missing []string
	for _, t := range tags {
		_, found, err := tx.LabelRow(ctx, t)
		if err != nil {
			return err
		}
		if !found {
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if !create {
		all, err := tx.LabelKeys(ctx)
		if err != nil {
			return err
		}
		return &LabelsError{Missing: missing, Existing: all}
	}
	for _, t := range missing {
		if len([]rune(t)) > 60 {
			return i18n.Invalid("err.label.name_long", t)
		}
		if err := tx.InsertQuickLabel(ctx, t); err != nil {
			return err
		}
		if err := tx.Audit(ctx, author, LabelSubject(t), Ev("au.label_created_edit")); err != nil {
			return err
		}
	}
	return nil
}

// CreateLabel заводит метку и возвращает её ключ; метку перечитывает вызывающий.
func CreateLabel(ctx context.Context, r AdminRepo, in LabelInput) (string, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return "", err
	}
	keys := NormTags([]string{in.Key})
	if len(keys) != 1 {
		return "", i18n.Invalid("err.label.key", in.Key)
	}
	key := keys[0]
	if len([]rune(key)) > 60 {
		return "", i18n.Invalid("err.label.key_long")
	}
	name := key
	var err error
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		if name, err = CheckName(i18n.Key("err.w.label_name"), *in.Name, 60); err != nil {
			return "", err
		}
	}
	color, desc := "", ""
	if in.Color != nil {
		if color, err = NormColor(*in.Color); err != nil {
			return "", err
		}
	}
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
	}
	err = r.Write(ctx, func(tx AdminTx) error {
		if _, found, _ := tx.LabelRow(ctx, key); found {
			return i18n.Conflict("err.conflict.label_exists", key)
		}
		if taken, err := labelNameTaken(ctx, tx, name, key); err != nil {
			return err
		} else if taken {
			return i18n.Conflict("err.conflict.label_name_exists", name)
		}
		if err := tx.InsertLabel(ctx, key, name, color, desc); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, LabelSubject(key), Ev("au.label_created", name))
	})
	return key, err
}

// UpdateLabel — имя, цвет, описание.
func UpdateLabel(ctx context.Context, r AdminRepo, key string, in LabelInput) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx AdminTx) error {
		row, found, err := tx.LabelRow(ctx, key)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.label", key)
		}
		name, color, desc := row.Name, row.Color, row.Description
		var ch []i18n.M
		if in.Name != nil {
			v, err := CheckName(i18n.Key("err.w.label_name"), *in.Name, 60)
			if err != nil {
				return err
			}
			if v != name {
				if taken, err := labelNameTaken(ctx, tx, v, key); err != nil {
					return err
				} else if taken {
					return i18n.Conflict("err.conflict.label_name_exists", v)
				}
				ch = append(ch, Ev("ev.name_change", name, v))
				name = v
			}
		}
		if in.Color != nil {
			v, err := NormColor(*in.Color)
			if err != nil {
				return err
			}
			if v != color {
				ch = append(ch, Ev("ev.color_change", OptStr(color), OptStr(v)))
				color = v
			}
		}
		if in.Description != nil && strings.TrimSpace(*in.Description) != desc {
			desc = strings.TrimSpace(*in.Description)
			if len([]rune(desc)) > 500 {
				return i18n.Invalid("err.label.description_long")
			}
			ch = append(ch, Ev("au.label_desc"))
		}
		if len(ch) == 0 {
			return nil
		}
		if err := tx.SaveLabel(ctx, key, name, color, desc); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, LabelSubject(key), Ev("au.label_changed", Join(ch...)))
	})
}

// MergeLabel вливает метку from в into одной транзакцией: на каждой задаче from заменяется на into,
// событие на каждой. Задачи архивных проектов только для чтения — их не трогаем (skipped), и from
// остаётся ради них.
func MergeLabel(ctx context.Context, r AdminRepo, from, into, author string) (skipped int, err error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return 0, err
	}
	if from == into {
		return 0, i18n.Invalid("err.label.merge_self")
	}
	author = AuthorOr(author)
	err = r.Write(ctx, func(tx AdminTx) error {
		src, found, err := tx.LabelRow(ctx, from)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.label", from)
		}
		dst, found, err := tx.LabelRow(ctx, into)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.label", into)
		}
		fn, in := src.Name, dst.Name
		ids, err := tx.LabelTasks(ctx, from, false)
		if err != nil {
			return err
		}
		arch, err := tx.LabelTasks(ctx, from, true)
		if err != nil {
			return err
		}
		skipped = len(arch)
		for _, id := range ids {
			if err := tx.Retag(ctx, id, from, into); err != nil {
				return err
			}
			if err := tx.Emit(ctx, &EntryAppended{Task: id, Author: author, Touch: true, Event: Ev("ev.label_merged", fn, in)}); err != nil {
				return err
			}
		}
		text := Ev("au.label_merged", fn, from, in, len(ids), "")
		if skipped == 0 {
			if err := tx.RemoveLabel(ctx, from); err != nil {
				return err
			}
		} else {
			text = Ev("au.label_merged", fn, from, in, len(ids), Ev("au.label_merged_tail", skipped, fn))
		}
		return tx.Audit(ctx, author, LabelSubject(into), text)
	})
	return skipped, err
}

// DeleteLabel снимает метку с задач (confirm — их число, иначе ConfirmError) и удаляет её. Задачи
// архивных проектов не трогаются: если метка есть на них, она снимается только с живых и остаётся
// (skipped — сколько таких задач).
func DeleteLabel(ctx context.Context, r AdminRepo, key string, confirm int, author string) (skipped int, err error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return 0, err
	}
	author = AuthorOr(author)
	err = r.Write(ctx, func(tx AdminTx) error {
		row, found, err := tx.LabelRow(ctx, key)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.label", key)
		}
		name := row.Name
		ids, err := tx.LabelTasks(ctx, key, false)
		if err != nil {
			return err
		}
		arch, err := tx.LabelTasks(ctx, key, true)
		if err != nil {
			return err
		}
		skipped = len(arch)
		if len(ids) == 0 && skipped > 0 {
			return i18n.Invalid("err.label.archived_only", name, skipped)
		}
		if len(ids) > 0 && confirm != len(ids) {
			return NewConfirmError(nil, len(ids), "err.label.delete_confirm", name, len(ids), len(ids))
		}
		for _, id := range ids {
			if err := tx.RemoveTag(ctx, id, key); err != nil {
				return err
			}
			if err := tx.Emit(ctx, &EntryAppended{Task: id, Author: author, Touch: true, Event: Ev("ev.label_deleted", name)}); err != nil {
				return err
			}
		}
		if skipped > 0 {
			return tx.Audit(ctx, author, LabelSubject(key), Ev("au.label_unset", name, len(ids), skipped))
		}
		if err := tx.RemoveLabel(ctx, key); err != nil {
			return err
		}
		return tx.Audit(ctx, author, LabelSubject(key), Ev("au.label_removed", name, len(ids)))
	})
	return skipped, err
}
