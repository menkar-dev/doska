package issue

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Релизы (версии проекта). У задачи не больше одной версии, и только своего проекта (держит и триггер в
// базе); перенос в другой проект её снимает. «Выпустить» требует выбрать, куда уходят незакрытые задачи:
// молча хвост не переезжает.

// Version — версия с прогрессом по задачам.
type Version struct {
	ID          int64  `json:"id"`
	Project     string `json:"project"`
	Name        string `json:"name"`
	Description string `json:"description"`
	StartDate   string `json:"start_date,omitempty"`
	ReleaseDate string `json:"release_date,omitempty"`
	Status      string `json:"status"` // unreleased | released
	ReleasedAt  string `json:"released_at,omitempty"`
	// Прогресс: отменённые не считаются ни в итог, ни в готовое.
	Tasks       int  `json:"tasks"`
	Done        int  `json:"done"`
	Open        int  `json:"open"`
	Points      int  `json:"points"`
	DonePoints  int  `json:"done_points"`
	Unestimated int  `json:"unestimated"`
	Overdue     bool `json:"overdue,omitempty"`
}

// Percent — доля готовых SP (а без оценок — доля готовых задач).
func (v *Version) Percent() int {
	if v.Points > 0 {
		return v.DonePoints * 100 / v.Points
	}
	if v.Tasks > 0 {
		return v.Done * 100 / v.Tasks
	}
	return 0
}

// VersionInput — создание и правка версии; nil — не трогать.
type VersionInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	StartDate   *string `json:"start_date"`
	ReleaseDate *string `json:"release_date"`
	Author      string  `json:"author"`
}

// ReleaseInput — выпуск версии. MoveTo — куда незакрытые задачи: номер или имя версии того же проекта,
// "next" — ближайшая невыпущенная, "none" — снять версию.
type ReleaseInput struct {
	MoveTo      string `json:"move_to"`
	ReleaseDate string `json:"release_date"` // пусто — сегодня (если дата не стояла)
	Author      string `json:"author"`
}

// ReleaseResult — что сделал выпуск; Version перечитывает вызывающий: числа зависят от принципала.
type ReleaseResult struct {
	Version *Version `json:"version"`
	Moved   []Ref    `json:"moved"`
	MovedTo string   `json:"moved_to,omitempty"` // имя версии или пусто — версия снята
}

// VersionReader — чтения, на которых версию находят по номеру или имени.
type VersionReader interface {
	// VersionByNumber — проект версии с номером id; found == false, если такой версии нет.
	VersionByNumber(ctx context.Context, id int64) (project string, found bool, err error)
	// VersionByName — номер версии проекта с таким именем.
	VersionByName(ctx context.Context, project, name string) (id int64, found bool, err error)
	// OpenVersionNames — имена невыпущенных версий проекта в порядке выпуска.
	OpenVersionNames(ctx context.Context, project string) ([]string, error)
	// VersionHead — имя и статус версии; нет такой — sql.ErrNoRows.
	VersionHead(ctx context.Context, id int64) (name, status string, err error)
}

// VersionReads — чтения сценариев версий.
type VersionReads interface {
	// Version — версия с прогрессом; нет такой — NotFound.
	Version(ctx context.Context, id int64) (*Version, error)
	VersionNameTaken(ctx context.Context, project, name string, except int64) (bool, error)
	// VersionTasks — задачи версии по номеру; openOnly — только незакрытые.
	VersionTasks(ctx context.Context, id int64, openOnly bool) ([]Ref, error)
	// UnreleasedVersions — невыпущенные версии проекта, кроме except, в порядке выпуска.
	UnreleasedVersions(ctx context.Context, project string, except int64) ([]*Version, error)
}

// VersionWrites — записи сценариев версий; пустая дата — NULL.
type VersionWrites interface {
	InsertVersion(ctx context.Context, project, name, description, start, release string) (int64, error)
	SaveVersion(ctx context.Context, id int64, name, description, start, release string) error
	// SetTaskVersion ставит задаче версию (nil — снимает) и сдвигает updated_at.
	SetTaskVersion(ctx context.Context, task int64, to *int64) error
	MarkReleased(ctx context.Context, id int64, releaseDate string) error
	MarkUnreleased(ctx context.Context, id int64) error
	// ClearVersion снимает версию со всех задач; RemoveVersion удаляет её строку.
	ClearVersion(ctx context.Context, id int64) error
	RemoveVersion(ctx context.Context, id int64) error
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

// ResolveVersion — версия проекта по номеру или имени. "", "0", "none" — без версии.
func ResolveVersion(ctx context.Context, q VersionReader, project, ref string) (*int64, error) {
	ref = strings.TrimSpace(ref)
	switch strings.ToLower(ref) {
	case "", "0", "none", "-":
		return nil, nil
	}
	if project == "" {
		return nil, i18n.Invalid("err.version.no_project")
	}
	var id int64
	var vp string
	var found bool
	var err error
	if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		id = n
		vp, found, err = q.VersionByNumber(ctx, n)
	} else {
		vp = project
		id, found, err = q.VersionByName(ctx, project, ref)
	}
	if err == nil && !found {
		names, _ := q.OpenVersionNames(ctx, project)
		return nil, i18n.Invalid("err.version.not_found_list",
			ref, project, OptStr(strings.Join(names, ", ")), project)
	}
	if err != nil {
		return nil, err
	}
	if vp != project {
		return nil, i18n.Invalid("err.version.wrong_project", id, vp, project)
	}
	return &id, nil
}

// OpenVersion — в выпущенную версию задачи не добавляют: её состав — история выпуска. Проверяется на
// каждом пути, где версия задаче ставится.
func OpenVersion(ctx context.Context, q VersionReader, id *int64) error {
	if id == nil {
		return nil
	}
	name, status, err := q.VersionHead(ctx, *id)
	if err != nil {
		return err
	}
	if status == "released" {
		return i18n.Invalid("err.version.released_add", name)
	}
	return nil
}

// VersionRef — номер версии по номеру или по имени в проекте (для MCP). visible проверяет, что номер виден читающему.
func VersionRef(ctx context.Context, q VersionReader, visible func(id int64) error, project, ref string) (int64, error) {
	if _, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(ref), "#"), 10, 64); err != nil && project == "" {
		return 0, i18n.Invalid("err.version.need_project_for_name", ref)
	}
	if project == "" {
		n, _ := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(ref), "#"), 10, 64)
		if err := visible(n); err != nil {
			return 0, err
		}
		return n, nil
	}
	id, err := ResolveVersion(ctx, q, project, ref)
	if err != nil {
		return 0, err
	}
	if id == nil {
		return 0, i18n.Invalid("err.version.specify")
	}
	return *id, nil
}

// NextVersion — ближайшая невыпущенная версия после v из open (в порядке версий); nil — других нет.
func NextVersion(open []*Version, v *Version) *Version {
	if len(open) == 0 {
		return nil
	}
	// Позже по порядку, иначе — первая из оставшихся.
	for _, x := range open {
		if v.ReleaseDate == "" || x.ReleaseDate == "" || x.ReleaseDate >= v.ReleaseDate {
			return x
		}
	}
	return open[0]
}

func nextVersion(ctx context.Context, q VersionReads, v *Version) (*Version, error) {
	open, err := q.UnreleasedVersions(ctx, v.Project, v.ID)
	if err != nil {
		return nil, err
	}
	return NextVersion(open, v), nil
}

// versionWritable — версию id можно менять: она есть и её проект не в архиве.
func versionWritable(ctx context.Context, tx AdminTx, id int64) (*Version, error) {
	v, err := tx.Version(ctx, id)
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
	if err := r.RequireAdmin(ctx); err != nil {
		return 0, err
	}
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
		if err := CheckProjectWritable(ctx, tx, project); err != nil {
			return err
		}
		if project == "" {
			return i18n.Invalid("err.version.need_project")
		}
		taken, _ := tx.VersionNameTaken(ctx, project, name, 0)
		if taken {
			return i18n.Conflict("err.conflict.version_exists", name, project)
		}
		if id, err = tx.InsertVersion(ctx, project, name, desc, start, rel); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, VersionSubject(id), Ev("au.version_created", name, project, datesNote(rel)))
	})
	return id, err
}

// UpdateVersion правит имя, описание и даты версии.
func UpdateVersion(ctx context.Context, r AdminRepo, id int64, in VersionInput) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx AdminTx) error {
		v, err := versionWritable(ctx, tx, id)
		if err != nil {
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
				dup, _ := tx.VersionNameTaken(ctx, v.Project, n, id)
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
		if err := tx.SaveVersion(ctx, id, name, desc, start, rel); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, VersionSubject(id), Ev("au.version_changed", v.Name, Join(changes...)))
	})
}

// ReleaseVersion выпускает версию, перенося незакрытые задачи туда, куда выбрано.
func ReleaseVersion(ctx context.Context, r AdminRepo, id int64, in ReleaseInput) (*ReleaseResult, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	author := AuthorOr(in.Author)
	res := &ReleaseResult{Moved: []Ref{}}
	err := r.Write(ctx, func(tx AdminTx) error {
		v, err := versionWritable(ctx, tx, id)
		if err != nil {
			return err
		}
		if v.Status == "released" {
			return i18n.Invalid("err.version.already_released", v.Name, v.ReleasedAt)
		}
		open, err := tx.VersionTasks(ctx, id, true)
		if err != nil {
			return err
		}
		var target *Version
		choice := strings.TrimSpace(in.MoveTo)
		if len(open) > 0 {
			switch strings.ToLower(choice) {
			case "":
				var hint any = i18n.Key("err.version.hint_base")
				if nv, _ := nextVersion(ctx, tx, v); nv != nil {
					hint = i18n.M{Key: "err.version.hint_next", Args: []any{nv.Name, hint}}
				}
				return NewConfirmError(open, len(open), "err.version.unfinished_choose", v.Name, len(open), hint)
			case "none", "-":
			case "next":
				if target, err = nextVersion(ctx, tx, v); err != nil {
					return err
				}
				if target == nil {
					return i18n.Invalid("err.version.no_other", v.Project)
				}
			default:
				vid, err := ResolveVersion(ctx, tx, v.Project, choice)
				if err != nil {
					return err
				}
				if vid == nil {
					return i18n.Invalid("err.version.move_to", choice)
				}
				if target, err = tx.Version(ctx, *vid); err != nil {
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
		if err := tx.MarkReleased(ctx, id, rel); err != nil {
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
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx AdminTx) error {
		v, err := versionWritable(ctx, tx, id)
		if err != nil {
			return err
		}
		if v.Status != "released" {
			return i18n.Invalid("err.version.not_released", v.Name)
		}
		if err := tx.MarkUnreleased(ctx, id); err != nil {
			return err
		}
		return tx.Audit(ctx, author, VersionSubject(id), Ev("au.version_unreleased", v.Name))
	})
}

// DeleteVersion удаляет версию; с задачами — только с подтверждением их числа (confirm), каждая получает событие.
func DeleteVersion(ctx context.Context, r AdminRepo, id int64, confirm int, author string) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	author = AuthorOr(author)
	return r.Write(ctx, func(tx AdminTx) error {
		v, err := versionWritable(ctx, tx, id)
		if err != nil {
			return err
		}
		tasks, err := tx.VersionTasks(ctx, id, false)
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
		if err := tx.RemoveVersion(ctx, id); err != nil {
			return err
		}
		return tx.Audit(ctx, author, VersionSubject(id), Ev("au.version_deleted", v.Name, v.Project, len(tasks)))
	})
}
