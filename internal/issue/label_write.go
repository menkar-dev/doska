package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Сценарии меток. Права не проверяют: администратора требует сервис.

func labelNameTaken(ctx context.Context, q LabelRepo, name, exceptKey string) (bool, error) {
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

// EnsureLabels проверяет, что метки есть; create — заводит недостающие. Невидимая пишущему метка — тоже
// недостающая, а при create берётся как есть: отказ или вторая вставка выдали бы, что ключ занят.
func EnsureLabels(ctx context.Context, tx interface {
	LabelTx() LabelTx
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}, tags []string, create bool, author string) error {
	lt := tx.LabelTx()
	var missing []string
	hidden := map[string]bool{}
	for _, t := range tags {
		exists, seen, err := lt.LabelSeen(ctx, t)
		if err != nil {
			return err
		}
		if !seen {
			missing = append(missing, t)
			hidden[t] = exists
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if !create {
		all, err := lt.LabelKeys(ctx)
		if err != nil {
			return err
		}
		return &LabelsError{Missing: missing, Existing: all}
	}
	for _, t := range missing {
		if len([]rune(t)) > 60 {
			return i18n.Invalid("err.label.name_long", t)
		}
		if hidden[t] {
			continue
		}
		if err := lt.InsertQuickLabel(ctx, t); err != nil {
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
		lt := tx.LabelTx()
		if _, found, err := lt.Label(ctx, key); err != nil {
			return err
		} else if found {
			return i18n.Conflict("err.conflict.label_exists", key)
		}
		if taken, err := labelNameTaken(ctx, lt, name, key); err != nil {
			return err
		} else if taken {
			return i18n.Conflict("err.conflict.label_name_exists", name)
		}
		if err := lt.InsertLabel(ctx, key, name, color, desc); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, LabelSubject(key), Ev("au.label_created", name))
	})
	return key, err
}

// UpdateLabel — имя, цвет, описание.
func UpdateLabel(ctx context.Context, r AdminRepo, key string, in LabelInput) error {
	return r.Write(ctx, func(tx AdminTx) error {
		lt := tx.LabelTx()
		row, found, err := lt.Label(ctx, key)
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
				if taken, err := labelNameTaken(ctx, lt, v, key); err != nil {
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
		if err := lt.SaveLabel(ctx, key, name, color, desc); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, LabelSubject(key), Ev("au.label_changed", Join(ch...)))
	})
}

// MergeLabel вливает метку from в into одной транзакцией: на каждой задаче from заменяется на into,
// событие на каждой. Задачи архивных проектов только для чтения — их не трогаем (skipped), и from
// остаётся ради них.
func MergeLabel(ctx context.Context, r AdminRepo, from, into, author string) (skipped int, err error) {
	if from == into {
		return 0, i18n.Invalid("err.label.merge_self")
	}
	author = AuthorOr(author)
	err = r.Write(ctx, func(tx AdminTx) error {
		lt := tx.LabelTx()
		src, found, err := lt.Label(ctx, from)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.label", from)
		}
		dst, found, err := lt.Label(ctx, into)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.label", into)
		}
		fn, in := src.Name, dst.Name
		ids, err := lt.LabelTasks(ctx, from, false)
		if err != nil {
			return err
		}
		arch, err := lt.LabelTasks(ctx, from, true)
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
			if err := lt.RemoveLabel(ctx, from); err != nil {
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
	author = AuthorOr(author)
	err = r.Write(ctx, func(tx AdminTx) error {
		lt := tx.LabelTx()
		row, found, err := lt.Label(ctx, key)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.label", key)
		}
		name := row.Name
		ids, err := lt.LabelTasks(ctx, key, false)
		if err != nil {
			return err
		}
		arch, err := lt.LabelTasks(ctx, key, true)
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
		if err := lt.RemoveLabel(ctx, key); err != nil {
			return err
		}
		return tx.Audit(ctx, author, LabelSubject(key), Ev("au.label_removed", name, len(ids)))
	})
	return skipped, err
}
