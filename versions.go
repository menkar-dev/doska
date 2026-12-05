package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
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

func (s *Store) scanVersions(q querier, where string, args ...any) ([]*Version, error) {
	rows, err := q.Query(`SELECT `+versionCols+` FROM versions v WHERE `+where+versionOrder, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Version{}
	today := s.now().Format(dateLayout)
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
	return s.scanVersions(s.db, where, project)
}

// AllVersions — версии всех проектов (для фильтров), без архивных проектов.
func (s *Store) AllVersions(ctx context.Context, released bool) ([]*Version, error) {
	where := `v.project IN (SELECT key FROM projects WHERE archived_at IS NULL)`
	if !released {
		where += ` AND v.status = 'unreleased'`
	}
	vis, vargs := visSQL(ctx, "v.project")
	if vis != "" {
		where += ` AND ` + vis
	}
	return s.scanVersions(s.db, where, vargs...)
}

func versionTx(s *Store, q querier, id int64) (*Version, error) {
	vs, err := s.scanVersions(q, `v.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, notFound("version #%d", id)
	}
	return vs[0], nil
}

func (s *Store) Version(ctx context.Context, id int64) (*Version, error) {
	v, err := versionTx(s, s.db, id)
	if err == nil && !canSee(ctx, v.Project) {
		return nil, notFound("version #%d", id)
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
		return "", invalid("empty version name")
	}
	if n := utf8.RuneCountInString(v); n > 60 {
		return "", invalid("version name is %d characters: at most 60 allowed", n)
	}
	if _, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
		// Иначе «3» в fix_version было бы не различить: номер версии или имя.
		return "", invalid("version name %q is digits only: add a letter or a dot (v3, 3.0)", v)
	}
	if reservedName(v) {
		return "", invalid("version name %q is reserved: move_to and fix_version use it to mean a choice, not a version", v)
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
	if err := checkDue(v); err != nil {
		return nil, "", invalid("date %q: expected YYYY-MM-DD", v)
	}
	if v == "" {
		return nil, "", nil
	}
	return v, v, nil
}

func (s *Store) CreateVersion(ctx context.Context, project string, in VersionInput) (*Version, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if in.Name == nil {
		return nil, invalid("empty version name")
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
		return nil, invalid("version description is longer than 2000 bytes")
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
		return nil, invalid("start %s is later than release %s", start, rel)
	}
	var id int64
	err = s.write(ctx, func(tx *sql.Tx) error {
		if err := projectWritable(tx, project); err != nil {
			return err
		}
		if project == "" {
			return invalid("a version is created in a project: specify the project")
		}
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM versions WHERE project = ? AND name = ?`, project, name).Scan(&n)
		if n > 0 {
			return fmt.Errorf("%w: version %q already exists in project %q", ErrConflict, name, project)
		}
		res, err := insertID(tx, `INSERT INTO versions(project, name, description, start_date, release_date, created_at)
			VALUES (?,?,?,?,?,?)`, project, name, desc, start, rel, s.stamp())
		if err != nil {
			return err
		}
		id = res
		return s.audit(tx, in.Author, "version:"+strconv.FormatInt(id, 10),
			fmt.Sprintf("Версия «%s» заведена в проекте %s%s", name, project, datesNote(rel)))
	})
	if err != nil {
		return nil, err
	}
	return s.Version(ctx, id)
}

func datesNote(rel any) string {
	if rel == nil {
		return ""
	}
	return ", выпуск " + rel.(string)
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
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		v, err := versionWritable(s, tx, id)
		if err != nil {
			return err
		}
		var changes []string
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
					return fmt.Errorf("%w: version %q already exists in project %q", ErrConflict, n, v.Project)
				}
				changes = append(changes, fmt.Sprintf("имя «%s» → «%s»", name, n))
				name = n
			}
		}
		if in.Description != nil && strings.TrimSpace(*in.Description) != desc {
			desc = strings.TrimSpace(*in.Description)
			if len(desc) > 2000 {
				return invalid("version description is longer than 2000 bytes")
			}
			changes = append(changes, "описание")
		}
		if in.StartDate != nil {
			_, d, err := optDate(in.StartDate)
			if err != nil {
				return err
			}
			if d != start {
				changes = append(changes, fmt.Sprintf("начало %s → %s", optStr(start), optStr(d)))
				start = d
			}
		}
		if in.ReleaseDate != nil {
			_, d, err := optDate(in.ReleaseDate)
			if err != nil {
				return err
			}
			if d != rel {
				changes = append(changes, fmt.Sprintf("выпуск %s → %s", optStr(rel), optStr(d)))
				rel = d
			}
		}
		if start != "" && rel != "" && start > rel {
			return invalid("start %s is later than release %s", start, rel)
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := tx.Exec(`UPDATE versions SET name = ?, description = ?, start_date = ?, release_date = ? WHERE id = ?`,
			name, desc, nullStr(start), nullStr(rel), id); err != nil {
			return err
		}
		return s.audit(tx, in.Author, "version:"+strconv.FormatInt(id, 10), "Версия «"+v.Name+"»: "+strings.Join(changes, ", "))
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

// nextVersion — ближайшая невыпущенная версия проекта после v (в порядке версий).
func (s *Store) nextVersion(q querier, v *Version) (*Version, error) {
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
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	author := authorOr(in.Author)
	res := &ReleaseResult{Moved: []Ref{}}
	err := s.write(ctx, func(tx *sql.Tx) error {
		v, err := versionWritable(s, tx, id)
		if err != nil {
			return err
		}
		if v.Status == "released" {
			return invalid("version \"%s\" was already released %s", v.Name, v.ReleasedAt)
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
				hint := "move_to=none — clear the version"
				if nv, _ := s.nextVersion(tx, v); nv != nil {
					hint = fmt.Sprintf("move_to=next — to \"%s\", %s", nv.Name, hint)
				}
				return &ConfirmError{Msg: fmt.Sprintf("version \"%s\" has %d unfinished issues — choose where they go: %s, or the name/number of another version of the project",
					v.Name, len(open), hint), Tasks: open, Count: len(open)}
			case "none", "-":
			case "next":
				if target, err = s.nextVersion(tx, v); err != nil {
					return err
				}
				if target == nil {
					return invalid("project %q has no other unreleased version: create one or choose move_to=none", v.Project)
				}
			default:
				vid, err := resolveVersion(tx, v.Project, choice)
				if err != nil {
					return err
				}
				if vid == nil {
					return invalid("move_to %q is not a version: to clear the version use move_to=none, to move — next or the name/number of an unreleased version", choice)
				}
				if target, err = versionTx(s, tx, *vid); err != nil {
					return err
				}
				if target.ID == id {
					return invalid("unfinished issues cannot stay in the version being released")
				}
				if target.Status == "released" {
					return invalid("version \"%s\" is already released — unfinished issues move to an unreleased one", target.Name)
				}
			}
		}
		why := " (выпуск «" + v.Name + "»)"
		for _, t := range open {
			var to *int64
			name := "—"
			if target != nil {
				to, name = &target.ID, target.Name
			}
			if _, err := tx.Exec(`UPDATE tasks SET fix_version = ?, updated_at = ? WHERE id = ?`, to, s.stamp(), t.ID); err != nil {
				return err
			}
			if err := s.logTx(tx, t.ID, "event", author, "Версия: "+v.Name+" → "+name+why); err != nil {
				return err
			}
		}
		res.Moved = open
		if target != nil {
			res.MovedTo = target.Name
		}
		rel := v.ReleaseDate
		if d := strings.TrimSpace(in.ReleaseDate); d != "" {
			if err := checkDue(d); err != nil {
				return err
			}
			rel = d
		}
		if rel == "" {
			rel = s.now().Format(dateLayout)
		}
		if _, err := tx.Exec(`UPDATE versions SET status = 'released', released_at = ?, release_date = ? WHERE id = ?`,
			s.stamp(), rel, id); err != nil {
			return err
		}
		msg := fmt.Sprintf("Версия «%s» выпущена %s", v.Name, rel)
		if len(open) > 0 {
			dest := "версия снята"
			if target != nil {
				dest = "перенесены в «" + target.Name + "»"
			}
			msg += fmt.Sprintf("; незакрытые задачи (%d): %s", len(open), dest)
		}
		return s.audit(tx, author, "version:"+strconv.FormatInt(id, 10), msg)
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
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		v, err := versionWritable(s, tx, id)
		if err != nil {
			return err
		}
		if v.Status != "released" {
			return invalid("version \"%s\" is not released", v.Name)
		}
		if _, err := tx.Exec(`UPDATE versions SET status = 'unreleased', released_at = NULL WHERE id = ?`, id); err != nil {
			return err
		}
		return s.audit(tx, author, "version:"+strconv.FormatInt(id, 10), "Версия «"+v.Name+"» снова не выпущена")
	})
	if err != nil {
		return nil, err
	}
	return s.Version(ctx, id)
}

// DeleteVersion удаляет версию; с задачами — только с подтверждением их
// числа (confirm), каждая получает событие.
func (s *Store) DeleteVersion(ctx context.Context, id int64, confirm int, author string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	author = authorOr(author)
	return s.write(ctx, func(tx *sql.Tx) error {
		v, err := versionWritable(s, tx, id)
		if err != nil {
			return err
		}
		tasks, err := refsTx(tx, `t.fix_version = ?`, id)
		if err != nil {
			return err
		}
		if len(tasks) > 0 && confirm != len(tasks) {
			return &ConfirmError{Msg: fmt.Sprintf("version \"%s\" is set on %d issues — it will be cleared from them; repeat with confirm=%d",
				v.Name, len(tasks), len(tasks)), Tasks: tasks, Count: len(tasks)}
		}
		for _, t := range tasks {
			if err := s.touchLog(tx, t.ID, author, "Версия: "+v.Name+" → — (версия удалена)"); err != nil {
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
			fmt.Sprintf("Версия «%s» проекта %s удалена, снята с задач: %d", v.Name, v.Project, len(tasks)))
	})
}

// resolveVersion — версия проекта по номеру или имени. "", "0", "none" — без версии.
func resolveVersion(q querier, project, ref string) (*int64, error) {
	ref = strings.TrimSpace(ref)
	switch strings.ToLower(ref) {
	case "", "0", "none", "-":
		return nil, nil
	}
	if project == "" {
		return nil, invalid("an issue without a project has no versions: move it to a project first")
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
		names, _ := stringList(q, `SELECT name FROM versions WHERE project = ? AND status = 'unreleased' ORDER BY release_date IS NULL, release_date, id`, project)
		return nil, invalid("version %q does not exist in project %q; unreleased: %s (list_versions / GET /api/projects/%s/versions)",
			ref, project, optStr(strings.Join(names, ", ")), project)
	}
	if err != nil {
		return nil, err
	}
	if vp != project {
		return nil, invalid("version #%d belongs to project %q, but the issue is in %q", id, vp, project)
	}
	return &id, nil
}

// openVersion — в выпущенную версию задачи не добавляют: её состав —
// история выпуска. Проверяется на каждом пути, где версия задаче ставится.
func openVersion(q querier, id *int64) error {
	if id == nil {
		return nil
	}
	var name, status string
	if err := q.QueryRow(`SELECT name, status FROM versions WHERE id = ?`, *id).Scan(&name, &status); err != nil {
		return err
	}
	if status == "released" {
		return invalid("version \"%s\" is already released: its contents are release history, issues are not added to it — choose an unreleased one", name)
	}
	return nil
}

func stringList(q querier, query string, args ...any) ([]string, error) {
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

// versionRef — номер версии по номеру или по имени в проекте (для MCP).
func (s *Store) versionRef(ctx context.Context, project, ref string) (int64, error) {
	if _, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(ref), "#"), 10, 64); err != nil && project == "" {
		return 0, invalid("version %q by name — specify project as well", ref)
	}
	if project == "" {
		n, _ := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(ref), "#"), 10, 64)
		if _, err := s.Version(ctx, n); err != nil {
			return 0, err
		}
		return n, nil
	}
	id, err := resolveVersion(s.db, project, ref)
	if err != nil {
		return 0, err
	}
	if id == nil {
		return 0, invalid("specify a version")
	}
	return *id, nil
}

// VersionTasks — задачи версии по рангу, вместе с закрытыми.
func (s *Store) VersionTasks(ctx context.Context, id int64) ([]*Task, error) {
	return s.List(ctx, Filter{FixVersion: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}
