package issue

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Релизы (версии проекта): создание, правка, выпуск, возврат, удаление. У задачи не больше одной версии, и
// только своего проекта (держит и триггер в базе); перенос в другой проект её снимает. «Выпустить» требует
// выбрать, куда уходят незакрытые задачи: молча хвост не переезжает. Права не проверяют — их держит сервис.

// VersionInput — создание и правка версии; nil — не трогать.
type VersionInput struct {
	Name        *string
	Description *string
	StartDate   *string
	ReleaseDate *string
	Author      string
	IfSeen      map[string]string // см. CheckSeen
}

// ReleaseInput — выпуск версии. MoveTo — куда незакрытые задачи: номер или имя версии того же проекта,
// "next" — ближайшая невыпущенная, "none" — снять версию.
type ReleaseInput struct {
	MoveTo      string
	ReleaseDate string // пусто — сегодня (если дата не стояла)
	Author      string
}

// ReleaseResult — что сделал выпуск; саму версию перечитывает вызывающий: числа зависят от принципала.
type ReleaseResult struct {
	Moved   []Ref
	MovedTo string // имя версии или пусто — версия снята
}

// VersionSubject — адресат записи журнала настроек о версии.
func VersionSubject(id int64) string { return "version:" + strconv.FormatInt(id, 10) }

func CheckVersionName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", i18n.Invalid("err.version.empty_name")
	}
	if n := utf8.RuneCountInString(v); n > 60 {
		return "", i18n.Invalid("err.version.name_long", n)
	}
	if _, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
		// Иначе «3» в fix_version было бы не различить: номер версии или имя.
		return "", i18n.Invalid("err.version.name_digits", v)
	}
	if ReservedName(v) {
		return "", i18n.Invalid("err.version.name_reserved", v)
	}
	return v, nil
}

// optDate — дата версии: пустая — «нет даты».
func optDate(p *string) (string, error) {
	v := strings.TrimSpace(*p)
	if err := CheckDue(v); err != nil {
		return "", i18n.Invalid("err.sprint.date", v)
	}
	return v, nil
}

func datesNote(rel string) any {
	if rel == "" {
		return ""
	}
	return Ev("au.ver_release_note", rel)
}

func nextVersion(ctx context.Context, q VersionRepo, v *Version) (*Version, error) {
	open, err := q.UnreleasedVersions(ctx, v.Project, v.ID)
	if err != nil {
		return nil, err
	}
	return NextVersion(open, v), nil
}

// versionWritable — версию id можно менять: она есть и её проект не в архиве.
func versionWritable(ctx context.Context, tx AdminTx, vt VersionTx, id int64) (*Version, error) {
	v, err := LoadVersion(ctx, vt, id)
	if err != nil {
		return nil, err
	}
	if err := CheckProjectWritable(ctx, tx, v.Project); err != nil {
		return nil, err
	}
	return v, nil
}

// CreateVersion заводит версию проекта; номер её перечитывает вызывающий.
func CreateVersion(ctx context.Context, r AdminRepo, project string, in VersionInput) (int64, error) {
	if in.Name == nil {
		return 0, i18n.Invalid("err.version.empty_name")
	}
	name, err := CheckVersionName(*in.Name)
	if err != nil {
		return 0, err
	}
	desc := ""
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
	}
	if len(desc) > 2000 {
		return 0, i18n.Invalid("err.version.description_long")
	}
	var start, rel string
	if in.StartDate != nil {
		if start, err = optDate(in.StartDate); err != nil {
			return 0, err
		}
	}
	if in.ReleaseDate != nil {
		if rel, err = optDate(in.ReleaseDate); err != nil {
			return 0, err
		}
	}
	if start != "" && rel != "" && start > rel {
		return 0, i18n.Invalid("err.version.start_after_release", start, rel)
	}
	var id int64
	err = r.Write(ctx, func(tx AdminTx) error {
		vt := tx.VersionTx()
		if err := CheckProjectWritable(ctx, tx, project); err != nil {
			return err
		}
		if project == "" {
			return i18n.Invalid("err.version.need_project")
		}
		taken, err := vt.VersionNameTaken(ctx, project, name, 0)
		if err != nil {
			return err
		}
		if taken {
			return i18n.Conflict("err.conflict.version_exists", name, project)
		}
		if id, err = vt.InsertVersion(ctx, project, name, desc, start, rel); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, VersionSubject(id), Ev("au.version_created", name, project, datesNote(rel)))
	})
	return id, err
}

// UpdateVersion правит имя, описание и даты версии.
func UpdateVersion(ctx context.Context, r AdminRepo, id int64, in VersionInput) error {
	return r.Write(ctx, func(tx AdminTx) error {
		vt := tx.VersionTx()
		v, err := versionWritable(ctx, tx, vt, id)
		if err != nil {
			return err
		}
		if err := CheckSeen(in.IfSeen, map[string]string{"name": v.Name, "description": v.Description,
			"start_date": v.StartDate, "release_date": v.ReleaseDate}); err != nil {
			return err
		}
		var changes []i18n.M
		name, desc, start, rel := v.Name, v.Description, v.StartDate, v.ReleaseDate
		if in.Name != nil {
			n, err := CheckVersionName(*in.Name)
			if err != nil {
				return err
			}
			if n != name {
				dup, err := vt.VersionNameTaken(ctx, v.Project, n, id)
				if err != nil {
					return err
				}
				if dup {
					return i18n.Conflict("err.conflict.version_exists", n, v.Project)
				}
				changes = append(changes, Ev("ev.name_change", name, n))
				name = n
			}
		}
		if in.Description != nil && strings.TrimSpace(*in.Description) != desc {
			desc = strings.TrimSpace(*in.Description)
			if len(desc) > 2000 {
				return i18n.Invalid("err.version.description_long")
			}
			changes = append(changes, Ev("au.ver_desc"))
		}
		if in.StartDate != nil {
			d, err := optDate(in.StartDate)
			if err != nil {
				return err
			}
			if d != start {
				changes = append(changes, Ev("ev.sp_start", OptStr(start), OptStr(d)))
				start = d
			}
		}
		if in.ReleaseDate != nil {
			d, err := optDate(in.ReleaseDate)
			if err != nil {
				return err
			}
			if d != rel {
				changes = append(changes, Ev("au.ver_release", OptStr(rel), OptStr(d)))
				rel = d
			}
		}
		if start != "" && rel != "" && start > rel {
			return i18n.Invalid("err.version.start_after_release", start, rel)
		}
		if len(changes) == 0 {
			return nil
		}
		if err := vt.SaveVersion(ctx, id, name, desc, start, rel); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, VersionSubject(id), Ev("au.version_changed", v.Name, Join(changes...)))
	})
}

// ReleaseVersion выпускает версию, перенося незакрытые задачи туда, куда выбрано.
func ReleaseVersion(ctx context.Context, r AdminRepo, id int64, in ReleaseInput) (*ReleaseResult, error) {
	author := AuthorOr(in.Author)
	res := &ReleaseResult{Moved: []Ref{}}
	err := r.Write(ctx, func(tx AdminTx) error {
		vt := tx.VersionTx()
		v, err := versionWritable(ctx, tx, vt, id)
		if err != nil {
			return err
		}
		if v.Status == "released" {
			return i18n.Invalid("err.version.already_released", v.Name, v.ReleasedAt)
		}
		open, err := vt.VersionTasks(ctx, id, true)
		if err != nil {
			return err
		}
		var target *Version
		choice := strings.TrimSpace(in.MoveTo)
		if len(open) > 0 {
			switch strings.ToLower(choice) {
			case "":
				var hint any = i18n.Key("err.version.hint_base")
				if nv, _ := nextVersion(ctx, vt, v); nv != nil {
					hint = i18n.M{Key: "err.version.hint_next", Args: []any{nv.Name, hint}}
				}
				return NewConfirmError(open, len(open), "err.version.unfinished_choose", v.Name, len(open), hint)
			case "none", "-":
			case "next":
				if target, err = nextVersion(ctx, vt, v); err != nil {
					return err
				}
				if target == nil {
					return i18n.Invalid("err.version.no_other", v.Project)
				}
			default:
				vid, err := ResolveVersion(ctx, vt, v.Project, choice)
				if err != nil {
					return err
				}
				if vid == nil {
					return i18n.Invalid("err.version.move_to", choice)
				}
				if target, err = LoadVersion(ctx, vt, *vid); err != nil {
					return err
				}
				if target.ID == id {
					return i18n.Invalid("err.version.unfinished_stay")
				}
				if target.Status == "released" {
					return i18n.Invalid("err.version.target_released", target.Name)
				}
			}
		}
		why := Paren{Ev("ev.why_release", v.Name)}
		for _, t := range open {
			var to *int64
			name := "—"
			if target != nil {
				to, name = &target.ID, target.Name
			}
			if err := tx.SetTaskVersion(ctx, t.ID, to); err != nil {
				return err
			}
			if err := tx.Emit(ctx, &EntryAppended{Task: t.ID, Author: author, Event: Ev("ev.chg", Fld("Fix version"), v.Name, name, why)}); err != nil {
				return err
			}
		}
		res.Moved = open
		if target != nil {
			res.MovedTo = target.Name
		}
		rel := v.ReleaseDate
		if d := strings.TrimSpace(in.ReleaseDate); d != "" {
			if err := CheckDue(d); err != nil {
				return err
			}
			rel = d
		}
		if rel == "" {
			rel = tx.Today()
		}
		if err := vt.MarkReleased(ctx, id, rel); err != nil {
			return err
		}
		var tail any = ""
		if len(open) > 0 {
			var dest any = i18n.Key("au.ver_unset")
			if target != nil {
				dest = Ev("au.ver_moved_to", target.Name)
			}
			tail = Ev("au.ver_tail", len(open), dest)
		}
		return tx.Audit(ctx, author, VersionSubject(id), Ev("au.version_released", v.Name, rel, tail))
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// UnreleaseVersion возвращает версию в невыпущенные. Задачи не трогает.
func UnreleaseVersion(ctx context.Context, r AdminRepo, id int64, author string) error {
	return r.Write(ctx, func(tx AdminTx) error {
		vt := tx.VersionTx()
		v, err := versionWritable(ctx, tx, vt, id)
		if err != nil {
			return err
		}
		if v.Status != "released" {
			return i18n.Invalid("err.version.not_released", v.Name)
		}
		if err := vt.MarkUnreleased(ctx, id); err != nil {
			return err
		}
		return tx.Audit(ctx, author, VersionSubject(id), Ev("au.version_unreleased", v.Name))
	})
}

// DeleteVersion удаляет версию; с задачами — только с подтверждением их числа (confirm), каждая получает событие.
func DeleteVersion(ctx context.Context, r AdminRepo, id int64, confirm int, author string) error {
	author = AuthorOr(author)
	return r.Write(ctx, func(tx AdminTx) error {
		vt := tx.VersionTx()
		v, err := versionWritable(ctx, tx, vt, id)
		if err != nil {
			return err
		}
		tasks, err := vt.VersionTasks(ctx, id, false)
		if err != nil {
			return err
		}
		if len(tasks) > 0 && confirm != len(tasks) {
			return NewConfirmError(tasks, len(tasks), "err.version.delete_confirm", v.Name, len(tasks), len(tasks))
		}
		for _, t := range tasks {
			if err := tx.Emit(ctx, &EntryAppended{Task: t.ID, Author: author, Touch: true,
				Event: Ev("ev.chg", Fld("Fix version"), v.Name, "—", Paren{i18n.Key("ev.why_version_deleted")})}); err != nil {
				return err
			}
		}
		if err := tx.ClearVersion(ctx, id); err != nil {
			return err
		}
		if err := vt.RemoveVersion(ctx, id); err != nil {
			return err
		}
		return tx.Audit(ctx, author, VersionSubject(id), Ev("au.version_deleted", v.Name, v.Project, len(tasks)))
	})
}
