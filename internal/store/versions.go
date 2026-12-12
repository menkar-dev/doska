package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Релизы (версии проекта). У задачи не больше одной версии, и только своего проекта
// (держит и триггер в базе); перенос в другой проект её снимает. «Выпустить» требует
// выбрать, куда уходят незакрытые задачи: молча хвост не переезжает.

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

const versionCols = `v.id, v.project, v.name, v.description, v.start_date, v.release_date, v.status, v.released_at,
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled'),
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category = 'done'),
	(SELECT COALESCE(SUM(t.points), 0) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled'),
	(SELECT COALESCE(SUM(t.points), 0) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category = 'done'),
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled' AND t.points IS NULL)`

// versionOrder — порядок версий: по дате выпуска (без даты — в конце), затем по заведению.
const versionOrder = ` ORDER BY v.release_date IS NULL, v.release_date, v.id`

func (s *Store) scanVersions(q Querier, where string, args ...any) ([]*Version, error) {
	rows, err := q.Query(`SELECT `+versionCols+` FROM versions v WHERE `+where+versionOrder, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Version{}
	today := s.Now().Format(DateLayout)
	for rows.Next() {
		var v Version
		var start, rel, at sql.NullString
		if err := rows.Scan(&v.ID, &v.Project, &v.Name, &v.Description, &start, &rel, &v.Status, &at,
			&v.Tasks, &v.Done, &v.Points, &v.DonePoints, &v.Unestimated); err != nil {
			return nil, err
		}
		v.StartDate, v.ReleaseDate, v.ReleasedAt = start.String, rel.String, at.String
		v.Open = v.Tasks - v.Done
		v.Overdue = v.Status == "unreleased" && v.ReleaseDate != "" && v.ReleaseDate < today
		out = append(out, &v)
	}
	return out, rows.Err()
}

// Versions — версии проекта; released — и выпущенные.
func (s *Store) Versions(ctx context.Context, project string, released bool) ([]*Version, error) {
	if _, err := s.Project(ctx, project); err != nil {
		return nil, err
	}
	where := `v.project = ?`
	if !released {
		where += ` AND v.status = 'unreleased'`
	}
	return s.scanVersions(s.DB, where, project)
}

// AllVersions — версии всех проектов (для фильтров), без архивных проектов.
func (s *Store) AllVersions(ctx context.Context, released bool) ([]*Version, error) {
	where := `v.project IN (SELECT key FROM projects WHERE archived_at IS NULL)`
	if !released {
		where += ` AND v.status = 'unreleased'`
	}
	vis, vargs := VisSQL(ctx, "v.project")
	if vis != "" {
		where += ` AND ` + vis
	}
	return s.scanVersions(s.DB, where, vargs...)
}

func versionTx(s *Store, q Querier, id int64) (*Version, error) {
	vs, err := s.scanVersions(q, `v.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, i18n.NotFound("err.nf.version_id", id)
	}
	return vs[0], nil
}

func (s *Store) Version(ctx context.Context, id int64) (*Version, error) {
	v, err := versionTx(s, s.DB, id)
	if err == nil && !canSee(ctx, v.Project) {
		return nil, i18n.NotFound("err.nf.version_id", id)
	}
	return v, err
}

// VersionInput — создание и правка версии; nil — не трогать.
type VersionInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	StartDate   *string `json:"start_date"`
	ReleaseDate *string `json:"release_date"`
	Author      string  `json:"author"`
}

func checkVersionName(v string) (string, error) {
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
	if reservedName(v) {
		return "", i18n.Invalid("err.version.name_reserved", v)
	}
	return v, nil
}

// reservedName — слова, которыми в fix_version, sprint и move_to выбирают
// действие («next», «backlog», …): версия или спринт с таким именем были бы
// неотличимы от выбора.
func reservedName(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "backlog", "next", "new", "none", "active", "-", "—", "0":
		return true
	}
	return false
}

func optDate(p *string) (any, string, error) {
	v := strings.TrimSpace(*p)
	if err := issue.CheckDue(v); err != nil {
		return nil, "", i18n.Invalid("err.sprint.date", v)
	}
	if v == "" {
		return nil, "", nil
	}
	return v, v, nil
}

func (s *Store) CreateVersion(ctx context.Context, project string, in VersionInput) (*Version, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if in.Name == nil {
		return nil, i18n.Invalid("err.version.empty_name")
	}
	name, err := checkVersionName(*in.Name)
	if err != nil {
		return nil, err
	}
	desc := ""
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
	}
	if len(desc) > 2000 {
		return nil, i18n.Invalid("err.version.description_long")
	}
	var start, rel any
	if in.StartDate != nil {
		if start, _, err = optDate(in.StartDate); err != nil {
			return nil, err
		}
	}
	if in.ReleaseDate != nil {
		if rel, _, err = optDate(in.ReleaseDate); err != nil {
			return nil, err
		}
	}
	if start != nil && rel != nil && start.(string) > rel.(string) {
		return nil, i18n.Invalid("err.version.start_after_release", start, rel)
	}
	var id int64
	err = s.Write(ctx, func(tx *sql.Tx) error {
		if err := projectWritable(tx, project); err != nil {
			return err
		}
		if project == "" {
			return i18n.Invalid("err.version.need_project")
		}
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM versions WHERE project = ? AND name = ?`, project, name).Scan(&n)
		if n > 0 {
			return i18n.Conflict("err.conflict.version_exists", name, project)
		}
		res, err := InsertID(tx, `INSERT INTO versions(project, name, description, start_date, release_date, created_at)
			VALUES (?,?,?,?,?,?)`, project, name, desc, start, rel, s.Stamp())
		if err != nil {
			return err
		}
		id = res
		return s.audit(tx, in.Author, "version:"+strconv.FormatInt(id, 10),
			ev("au.version_created", name, project, datesNote(rel)))
	})
	if err != nil {
		return nil, err
	}
	return s.Version(ctx, id)
}

func datesNote(rel any) any {
	if rel == nil {
		return ""
	}
	return ev("au.ver_release_note", rel.(string))
}

// versionWritable — версию id можно менять: она есть и её проект не в архиве.
func versionWritable(s *Store, tx *sql.Tx, id int64) (*Version, error) {
	v, err := versionTx(s, tx, id)
	if err != nil {
		return nil, err
	}
	if err := projectWritable(tx, v.Project); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Store) UpdateVersion(ctx context.Context, id int64, in VersionInput) (*Version, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	err := s.Write(ctx, func(tx *sql.Tx) error {
		v, err := versionWritable(s, tx, id)
		if err != nil {
			return err
		}
		var changes []i18n.M
		name, desc, start, rel := v.Name, v.Description, v.StartDate, v.ReleaseDate
		if in.Name != nil {
			n, err := checkVersionName(*in.Name)
			if err != nil {
				return err
			}
			if n != name {
				var dup int
				tx.QueryRow(`SELECT COUNT(*) FROM versions WHERE project = ? AND name = ? AND id <> ?`, v.Project, n, id).Scan(&dup)
				if dup > 0 {
					return i18n.Conflict("err.conflict.version_exists", n, v.Project)
				}
				changes = append(changes, ev("ev.name_change", name, n))
				name = n
			}
		}
		if in.Description != nil && strings.TrimSpace(*in.Description) != desc {
			desc = strings.TrimSpace(*in.Description)
			if len(desc) > 2000 {
				return i18n.Invalid("err.version.description_long")
			}
			changes = append(changes, ev("au.ver_desc"))
		}
		if in.StartDate != nil {
			_, d, err := optDate(in.StartDate)
			if err != nil {
				return err
			}
			if d != start {
				changes = append(changes, ev("ev.sp_start", OptStr(start), OptStr(d)))
				start = d
			}
		}
		if in.ReleaseDate != nil {
			_, d, err := optDate(in.ReleaseDate)
			if err != nil {
				return err
			}
			if d != rel {
				changes = append(changes, ev("au.ver_release", OptStr(rel), OptStr(d)))
				rel = d
			}
		}
		if start != "" && rel != "" && start > rel {
			return i18n.Invalid("err.version.start_after_release", start, rel)
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := tx.Exec(`UPDATE versions SET name = ?, description = ?, start_date = ?, release_date = ? WHERE id = ?`,
			name, desc, nullStr(start), nullStr(rel), id); err != nil {
			return err
		}
		return s.audit(tx, in.Author, "version:"+strconv.FormatInt(id, 10), ev("au.version_changed", v.Name, evJoin(changes...)))
	})
	if err != nil {
		return nil, err
	}
	return s.Version(ctx, id)
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// ReleaseInput — выпуск версии. MoveTo — куда незакрытые задачи: номер или имя
// версии того же проекта, "next" — ближайшая невыпущенная, "none" — снять версию.
type ReleaseInput struct {
	MoveTo      string `json:"move_to"`
	ReleaseDate string `json:"release_date"` // пусто — сегодня (если дата не стояла)
	Author      string `json:"author"`
}

// ReleaseResult — что сделал выпуск.
type ReleaseResult struct {
	Version *Version `json:"version"`
	Moved   []Ref    `json:"moved"`
	MovedTo string   `json:"moved_to,omitempty"` // имя версии или пусто — версия снята
}

// NextVersion — ближайшая невыпущенная версия проекта после v (в порядке версий).
func (s *Store) NextVersion(q Querier, v *Version) (*Version, error) {
	vs, err := s.scanVersions(q, `v.project = ? AND v.status = 'unreleased' AND v.id <> ?`, v.Project, v.ID)
	if err != nil || len(vs) == 0 {
		return nil, err
	}
	// Позже по порядку, иначе — первая из оставшихся.
	for _, x := range vs {
		if v.ReleaseDate == "" || x.ReleaseDate == "" || x.ReleaseDate >= v.ReleaseDate {
			return x, nil
		}
	}
	return vs[0], nil
}

func (s *Store) ReleaseVersion(ctx context.Context, id int64, in ReleaseInput) (*ReleaseResult, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	author := authorOr(in.Author)
	res := &ReleaseResult{Moved: []Ref{}}
	err := s.Write(ctx, func(tx *sql.Tx) error {
		v, err := versionWritable(s, tx, id)
		if err != nil {
			return err
		}
		if v.Status == "released" {
			return i18n.Invalid("err.version.already_released", v.Name, v.ReleasedAt)
		}
		open, err := refsTx(tx, `t.fix_version = ? AND st.category NOT IN ('done', 'cancelled')`, id)
		if err != nil {
			return err
		}
		var target *Version
		choice := strings.TrimSpace(in.MoveTo)
		if len(open) > 0 {
			switch strings.ToLower(choice) {
			case "":
				var hint any = i18n.Key("err.version.hint_base")
				if nv, _ := s.NextVersion(tx, v); nv != nil {
					hint = i18n.M{Key: "err.version.hint_next", Args: []any{nv.Name, hint}}
				}
				return confirmErr(open, len(open), "err.version.unfinished_choose", v.Name, len(open), hint)
			case "none", "-":
			case "next":
				if target, err = s.NextVersion(tx, v); err != nil {
					return err
				}
				if target == nil {
					return i18n.Invalid("err.version.no_other", v.Project)
				}
			default:
				vid, err := resolveVersion(tx, v.Project, choice)
				if err != nil {
					return err
				}
				if vid == nil {
					return i18n.Invalid("err.version.move_to", choice)
				}
				if target, err = versionTx(s, tx, *vid); err != nil {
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
		why := Paren{ev("ev.why_release", v.Name)}
		for _, t := range open {
			var to *int64
			name := "—"
			if target != nil {
				to, name = &target.ID, target.Name
			}
			if _, err := tx.Exec(`UPDATE tasks SET fix_version = ?, updated_at = ? WHERE id = ?`, to, s.Stamp(), t.ID); err != nil {
				return err
			}
			if err := s.logTx(tx, t.ID, author, ev("ev.chg", Fld("Fix version"), v.Name, name, why)); err != nil {
				return err
			}
		}
		res.Moved = open
		if target != nil {
			res.MovedTo = target.Name
		}
		rel := v.ReleaseDate
		if d := strings.TrimSpace(in.ReleaseDate); d != "" {
			if err := issue.CheckDue(d); err != nil {
				return err
			}
			rel = d
		}
		if rel == "" {
			rel = s.Now().Format(DateLayout)
		}
		if _, err := tx.Exec(`UPDATE versions SET status = 'released', released_at = ?, release_date = ? WHERE id = ?`,
			s.Stamp(), rel, id); err != nil {
			return err
		}
		var tail any = ""
		if len(open) > 0 {
			var dest any = i18n.Key("au.ver_unset")
			if target != nil {
				dest = ev("au.ver_moved_to", target.Name)
			}
			tail = ev("au.ver_tail", len(open), dest)
		}
		return s.audit(tx, author, "version:"+strconv.FormatInt(id, 10), ev("au.version_released", v.Name, rel, tail))
	})
	if err != nil {
		return nil, err
	}
	if res.Version, err = s.Version(ctx, id); err != nil {
		return nil, err
	}
	return res, nil
}

// UnreleaseVersion возвращает версию в невыпущенные. Задачи не трогает.
func (s *Store) UnreleaseVersion(ctx context.Context, id int64, author string) (*Version, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	err := s.Write(ctx, func(tx *sql.Tx) error {
		v, err := versionWritable(s, tx, id)
		if err != nil {
			return err
		}
		if v.Status != "released" {
			return i18n.Invalid("err.version.not_released", v.Name)
		}
		if _, err := tx.Exec(`UPDATE versions SET status = 'unreleased', released_at = NULL WHERE id = ?`, id); err != nil {
			return err
		}
		return s.audit(tx, author, "version:"+strconv.FormatInt(id, 10), ev("au.version_unreleased", v.Name))
	})
	if err != nil {
		return nil, err
	}
	return s.Version(ctx, id)
}

// DeleteVersion удаляет версию; с задачами — только с подтверждением их
// числа (confirm), каждая получает событие.
func (s *Store) DeleteVersion(ctx context.Context, id int64, confirm int, author string) error {
	if err := RequireAdmin(ctx); err != nil {
		return err
	}
	author = authorOr(author)
	return s.Write(ctx, func(tx *sql.Tx) error {
		v, err := versionWritable(s, tx, id)
		if err != nil {
			return err
		}
		tasks, err := refsTx(tx, `t.fix_version = ?`, id)
		if err != nil {
			return err
		}
		if len(tasks) > 0 && confirm != len(tasks) {
			return confirmErr(tasks, len(tasks), "err.version.delete_confirm", v.Name, len(tasks), len(tasks))
		}
		for _, t := range tasks {
			if err := s.touchLog(tx, t.ID, author, ev("ev.chg", Fld("Fix version"), v.Name, "—", Paren{i18n.Key("ev.why_version_deleted")})); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE tasks SET fix_version = NULL WHERE fix_version = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM versions WHERE id = ?`, id); err != nil {
			return err
		}
		return s.audit(tx, author, "version:"+strconv.FormatInt(id, 10),
			ev("au.version_deleted", v.Name, v.Project, len(tasks)))
	})
}

// resolveVersion — версия проекта по номеру или имени. "", "0", "none" — без версии.
func resolveVersion(q Querier, project, ref string) (*int64, error) {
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
	var err error
	if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		err = q.QueryRow(`SELECT id, project FROM versions WHERE id = ?`, n).Scan(&id, &vp)
	} else {
		vp = project
		err = q.QueryRow(`SELECT id FROM versions WHERE project = ? AND name = ?`, project, ref).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		names, _ := StringList(q, `SELECT name FROM versions WHERE project = ? AND status = 'unreleased' ORDER BY release_date IS NULL, release_date, id`, project)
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

// openVersion — в выпущенную версию задачи не добавляют: её состав —
// история выпуска. Проверяется на каждом пути, где версия задаче ставится.
func openVersion(q Querier, id *int64) error {
	if id == nil {
		return nil
	}
	var name, status string
	if err := q.QueryRow(`SELECT name, status FROM versions WHERE id = ?`, *id).Scan(&name, &status); err != nil {
		return err
	}
	if status == "released" {
		return i18n.Invalid("err.version.released_add", name)
	}
	return nil
}

func StringList(q Querier, query string, args ...any) ([]string, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VersionRef — номер версии по номеру или по имени в проекте (для MCP).
func (s *Store) VersionRef(ctx context.Context, project, ref string) (int64, error) {
	if _, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(ref), "#"), 10, 64); err != nil && project == "" {
		return 0, i18n.Invalid("err.version.need_project_for_name", ref)
	}
	if project == "" {
		n, _ := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(ref), "#"), 10, 64)
		if _, err := s.Version(ctx, n); err != nil {
			return 0, err
		}
		return n, nil
	}
	id, err := resolveVersion(s.DB, project, ref)
	if err != nil {
		return 0, err
	}
	if id == nil {
		return 0, i18n.Invalid("err.version.specify")
	}
	return *id, nil
}

// VersionTasks — задачи версии по рангу, вместе с закрытыми.
func (s *Store) VersionTasks(ctx context.Context, id int64) ([]*Task, error) {
	return s.List(ctx, Filter{FixVersion: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}
