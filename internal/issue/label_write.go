package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The service requires an administrator; rights are not checked here.

func labelNameFree(ctx context.Context, q LabelRepo, key, name string) error {
	rows, err := q.LabelNames(ctx)
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, l := range rows {
		names[l.Key] = l.Name
	}
	if nameOwner(names, key, name) != "" {
		return i18n.Conflict("err.conflict.label_name_exists", name)
	}
	return nil
}

func EnsureLabels(ctx context.Context, tx interface {
	LabelTx() LabelTx
	AuditTx
}, tags []string, create bool, author string) error {
	lt := tx.LabelTx()
	var missing []string
	for _, t := range tags {
		_, found, err := lt.Label(ctx, t)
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
		if err := lt.InsertQuickLabel(ctx, t); err != nil {
			return err
		}
		if err := record(ctx, tx, author, LabelSubject(t), Ev("au.label_created_edit")); err != nil {
			return err
		}
	}
	return nil
}

func CreateLabel(ctx context.Context, r AdminRepo, in LabelInput) (string, error) {
	keys := NormTags([]string{in.Key})
	if len(keys) != 1 {
		return "", i18n.Invalid("err.label.key", in.Key)
	}
	key := keys[0]
	if len([]rune(key)) > 60 {
		return "", i18n.Invalid("err.label.key_long")
	}
	name, color, desc := key, "", ""
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		if err := setName(&name, in.Name, i18n.Key("err.w.label_name"), 60); err != nil {
			return "", err
		}
	}
	if err := setColor(&color, in.Color); err != nil {
		return "", err
	}
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
	}
	err := r.Write(ctx, func(tx AdminTx) error {
		lt := tx.LabelTx()
		if _, found, err := lt.Label(ctx, key); err != nil {
			return err
		} else if found {
			return i18n.Conflict("err.conflict.label_exists", key)
		}
		if err := labelNameFree(ctx, lt, key, name); err != nil {
			return err
		}
		if err := lt.InsertLabel(ctx, key, name, color, desc); err != nil {
			return err
		}
		return record(ctx, tx, in.Author, LabelSubject(key), Ev("au.label_created", name))
	})
	return key, err
}

func UpdateLabel(ctx context.Context, r AdminRepo, key string, in LabelInput) error {
	return r.Write(ctx, func(tx AdminTx) error {
		lt := tx.LabelTx()
		row, err := LoadLabel(ctx, lt, key)
		if err != nil {
			return err
		}
		name, color, desc := row.Name, row.Color, row.Description
		var ch []i18n.M
		if err := setName(&name, in.Name, i18n.Key("err.w.label_name"), 60); err != nil {
			return err
		}
		if name != row.Name {
			if err := labelNameFree(ctx, lt, key, name); err != nil {
				return err
			}
			ch = append(ch, Ev("ev.name_change", row.Name, name))
		}
		if err := setColor(&color, in.Color); err != nil {
			return err
		}
		if color != row.Color {
			ch = append(ch, Ev("ev.color_change", OptStr(row.Color), OptStr(color)))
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
		return record(ctx, tx, in.Author, LabelSubject(key), Ev("au.label_changed", Join(ch...)))
	})
}

// Issues of archived projects are left alone (skipped), and from is kept for them.
func MergeLabel(ctx context.Context, r AdminRepo, from, into, author string) (skipped int, err error) {
	if from == into {
		return 0, i18n.Invalid("err.label.merge_self")
	}
	author = AuthorOr(author)
	err = r.Write(ctx, func(tx AdminTx) error {
		lt := tx.LabelTx()
		src, err := LoadLabel(ctx, lt, from)
		if err != nil {
			return err
		}
		dst, err := LoadLabel(ctx, lt, into)
		if err != nil {
			return err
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
		return record(ctx, tx, author, LabelSubject(into), text)
	})
	return skipped, err
}

// confirm is the number of issues, else ConfirmError. The label stays on archived projects' issues (skipped).
func DeleteLabel(ctx context.Context, r AdminRepo, key string, confirm int, author string) (skipped int, err error) {
	author = AuthorOr(author)
	err = r.Write(ctx, func(tx AdminTx) error {
		lt := tx.LabelTx()
		row, err := LoadLabel(ctx, lt, key)
		if err != nil {
			return err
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
			return record(ctx, tx, author, LabelSubject(key), Ev("au.label_unset", name, len(ids), skipped))
		}
		if err := lt.RemoveLabel(ctx, key); err != nil {
			return err
		}
		return record(ctx, tx, author, LabelSubject(key), Ev("au.label_removed", name, len(ids)))
	})
	return skipped, err
}
