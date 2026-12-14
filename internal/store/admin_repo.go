package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/sqlq"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Репозиторий сценариев настроек доски: версии, фильтры, проекты, процессы, метки, настройки проекта. Читает и
// пишет строки, решений в нём нет — они в internal/issue (versions.go, filters.go, projects.go, workflows.go,
// labels.go, settings.go).

// AdminRepo — порт сценариев настроек над единицей работы хранилища.
func (s *Store) AdminRepo() issue.AdminRepo { return adminRepo{s} }

type adminRepo struct{ s *Store }

func (r adminRepo) RequireAdmin(ctx context.Context) error { return issue.RequireAdmin(IsAdmin(ctx)) }

func (r adminRepo) Reads() issue.AdminReads {
	return adminUnit{newIssueTx(r.s, nil, context.Background()), r.s.DB}
}

func (r adminRepo) HasBackup() bool { return r.s.Snapshot != nil }

func (r adminRepo) Backup(ctx context.Context) error { return r.s.Snapshot(ctx) }

func (r adminRepo) Write(ctx context.Context, fn func(issue.AdminTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(adminUnit{newIssueTx(r.s, tx, ctx), tx}) })
}

// adminUnit — единица работы настроек; Emit и Stamp берёт у issueTx. Чтение вне единицы — тот же тип над
// базой (tx пуст), поэтому чтения идут через q, записи — через tx.
type adminUnit struct {
	issueTx
	q Querier
}

func (u adminUnit) Today() string { return u.s.Today() }

func (u adminUnit) Audit(author, subject string, e i18n.M) error {
	return u.s.audit(u.tx, author, subject, e)
}

func (u adminUnit) ProjectState(key string) (archived, found bool, err error) {
	var arch sql.NullString
	err = u.q.QueryRow(`SELECT archived_at FROM projects WHERE key = ?`, key).Scan(&arch)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return arch.Valid, err == nil, err
}

func (u adminUnit) OpenProjectKeys() ([]string, error) {
	return StringList(u.q, `SELECT key FROM projects WHERE archived_at IS NULL ORDER BY key`)
}

func (u adminUnit) ProjectExists(key string) (bool, error) {
	var one int
	err := u.q.QueryRow(`SELECT 1 FROM projects WHERE key = ?`, key).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Версии.

func (u adminUnit) VersionByNumber(id int64) (string, bool, error) {
	var project string
	err := u.q.QueryRow(`SELECT project FROM versions WHERE id = ?`, id).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return project, err == nil, err
}

func (u adminUnit) VersionByName(project, name string) (int64, bool, error) {
	var id int64
	err := u.q.QueryRow(`SELECT id FROM versions WHERE project = ? AND name = ?`, project, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (u adminUnit) OpenVersionNames(project string) ([]string, error) {
	return StringList(u.q, `SELECT name FROM versions WHERE project = ? AND status = 'unreleased' ORDER BY release_date IS NULL, release_date, id`, project)
}

func (u adminUnit) VersionHead(id int64) (name, status string, err error) {
	err = u.q.QueryRow(`SELECT name, status FROM versions WHERE id = ?`, id).Scan(&name, &status)
	return name, status, err
}

func (u adminUnit) Version(id int64) (*issue.Version, error) { return versionTx(u.s, u.q, id) }

func (u adminUnit) VersionNameTaken(project, name string, except int64) (bool, error) {
	var n int
	u.q.QueryRow(`SELECT COUNT(*) FROM versions WHERE project = ? AND name = ? AND id <> ?`, project, name, except).Scan(&n)
	return n > 0, nil
}

func (u adminUnit) VersionTasks(id int64, openOnly bool) ([]issue.Ref, error) {
	if openOnly {
		return refsTx(u.q, `t.fix_version = ? AND st.category NOT IN ('done', 'cancelled')`, id)
	}
	return refsTx(u.q, `t.fix_version = ?`, id)
}

func (u adminUnit) UnreleasedVersions(project string, except int64) ([]*issue.Version, error) {
	return u.s.scanVersions(u.q, `v.project = ? AND v.status = 'unreleased' AND v.id <> ?`, project, except)
}

func (u adminUnit) InsertVersion(project, name, description, start, release string) (int64, error) {
	return InsertID(u.tx, `INSERT INTO versions(project, name, description, start_date, release_date, created_at)
		VALUES (?,?,?,?,?,?)`, project, name, description, nullStr(start), nullStr(release), u.s.Stamp())
}

func (u adminUnit) SaveVersion(id int64, name, description, start, release string) error {
	_, err := u.tx.Exec(`UPDATE versions SET name = ?, description = ?, start_date = ?, release_date = ? WHERE id = ?`,
		name, description, nullStr(start), nullStr(release), id)
	return err
}

func (u adminUnit) SetTaskVersion(task int64, to *int64) error {
	_, err := u.tx.Exec(`UPDATE tasks SET fix_version = ?, updated_at = ? WHERE id = ?`, to, u.s.Stamp(), task)
	return err
}

func (u adminUnit) MarkReleased(id int64, releaseDate string) error {
	_, err := u.tx.Exec(`UPDATE versions SET status = 'released', released_at = ?, release_date = ? WHERE id = ?`,
		u.s.Stamp(), releaseDate, id)
	return err
}

func (u adminUnit) MarkUnreleased(id int64) error {
	_, err := u.tx.Exec(`UPDATE versions SET status = 'unreleased', released_at = NULL WHERE id = ?`, id)
	return err
}

func (u adminUnit) ClearVersion(id int64) error {
	_, err := u.tx.Exec(`UPDATE tasks SET fix_version = NULL WHERE fix_version = ?`, id)
	return err
}

func (u adminUnit) RemoveVersion(id int64) error {
	_, err := u.tx.Exec(`DELETE FROM versions WHERE id = ?`, id)
	return err
}

// Фильтры.

func (u adminUnit) FilterByRef(ref string) (*issue.SavedFilter, error) { return filterByRef(u.q, ref) }

func (u adminUnit) ValidateJQL(jql string) error {
	_, err := CompileJQL(u.q, u.s.Dialect, jql, u.s.Now())
	return err
}

func (u adminUnit) InsertFilter(name, jql, author string) (int64, error) {
	return InsertID(u.tx, `INSERT INTO saved_filters(name, name_key, jql, author, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
		name, strings.ToLower(name), jql, author, u.s.Stamp(), u.s.Stamp())
}

func (u adminUnit) SaveFilter(id int64, name, jql string) error {
	_, err := u.tx.Exec(`UPDATE saved_filters SET name = ?, name_key = ?, jql = ?, updated_at = ? WHERE id = ?`,
		name, strings.ToLower(name), jql, u.s.Stamp(), id)
	return err
}

func (u adminUnit) RemoveFilter(id int64) error {
	_, err := u.tx.Exec(`DELETE FROM saved_filters WHERE id = ?`, id)
	return err
}

// Проекты.

func (u adminUnit) ProjectDetail(key string) (issue.ProjectDetail, bool, error) {
	var d issue.ProjectDetail
	var archived sql.NullString
	err := u.q.QueryRow(`SELECT name, color, COALESCE(prefix, ''), archived_at FROM projects WHERE key = ?`, key).
		Scan(&d.Name, &d.Color, &d.Prefix, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	d.Archived = archived.Valid
	return d, err == nil, err
}

func (u adminUnit) UsedPrefixes(key string) (others, retired []string, err error) {
	if others, err = StringList(u.q, `SELECT prefix FROM projects WHERE prefix IS NOT NULL AND key <> ?`, key); err != nil {
		return nil, nil, err
	}
	// Свой прежний префикс проект может вернуть, если все прежние ключи с ним — задачи этого же проекта:
	// номера в проекте не переиспользуются, так что старый ключ найдёт ту же задачу.
	retired, err = StringList(u.q, `SELECT pfx FROM (SELECT substr(k.key, 1, `+u.s.Dialect.pos("'-'", "k.key")+` - 1) AS pfx, t.project AS p
			FROM task_keys k JOIN tasks t ON t.id = k.task_id) x
		GROUP BY pfx HAVING pfx IS DISTINCT FROM (SELECT prefix FROM projects WHERE key = ?1)
			AND COUNT(CASE WHEN p IS DISTINCT FROM ?1 THEN 1 END) > 0`, key)
	return others, retired, err
}

func (u adminUnit) PrefixOwner(prefix, except string) (string, bool) {
	var other string
	err := u.q.QueryRow(`SELECT key FROM projects WHERE prefix = ? AND key <> ?`, prefix, except).Scan(&other)
	return other, err == nil
}

func (u adminUnit) ProjectTasks(project string, openOnly bool) ([]issue.Ref, error) {
	if openOnly {
		return refsTx(u.q, `t.project = ? AND st.category NOT IN ('done', 'cancelled')`, project)
	}
	return refsTx(u.q, `t.project = ?`, project)
}

func (u adminUnit) TaskLabels(ids []int64) string { return labelList(u.q, ids) }

func (u adminUnit) OtherLinked(task int64, project string) ([]int64, error) {
	rows, err := u.q.Query(`SELECT CASE WHEN src = ? THEN dst ELSE src END FROM task_links WHERE src = ? OR dst = ?`, task, task, task)
	if err != nil {
		return nil, err
	}
	var linked []int64
	for rows.Next() {
		var o int64
		if err := rows.Scan(&o); err != nil {
			rows.Close()
			return nil, err
		}
		linked = append(linked, o)
	}
	rows.Close()
	var out []int64
	for _, o := range linked {
		var op string
		u.q.QueryRow(`SELECT project FROM tasks WHERE id = ?`, o).Scan(&op)
		if op != project {
			out = append(out, o)
		}
	}
	return out, nil
}

func (u adminUnit) ProjectTaskCount(project string) int {
	var n int
	u.q.QueryRow(`SELECT COUNT(*) FROM tasks WHERE project = ?`, project).Scan(&n)
	return n
}

func (u adminUnit) InsertProject(key, name, color string, wid int64, prefix string) error {
	_, err := u.tx.Exec(`INSERT INTO projects(key, name, color, workflow_id, created_at, prefix) VALUES (?,?,?,?,?,?)`,
		key, name, color, wid, u.s.Stamp(), prefix)
	return err
}

func (u adminUnit) SaveProject(key, name, color, prefix string) error {
	_, err := u.tx.Exec(`UPDATE projects SET name = ?, color = ?, prefix = ? WHERE key = ?`, name, color, prefix, key)
	return err
}

func (u adminUnit) RetireKeys(project, prefix string) error {
	_, err := u.tx.Exec(`INSERT INTO task_keys(key, task_id)
		SELECT ? || '-' || seq, id FROM tasks WHERE project = ? AND seq IS NOT NULL ON CONFLICT DO NOTHING`, prefix, project)
	return err
}

func (u adminUnit) SetArchived(key string) error {
	_, err := u.tx.Exec(`UPDATE projects SET archived_at = ? WHERE key = ?`, u.s.Stamp(), key)
	return err
}

func (u adminUnit) Restore(key string) (bool, error) {
	res, err := u.tx.Exec(`UPDATE projects SET archived_at = NULL WHERE key = ? AND archived_at IS NOT NULL`, key)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (u adminUnit) RemoveProjectTasks(key string) error {
	_, err := u.tx.Exec(`DELETE FROM tasks WHERE project = ?`, key)
	return err
}

func (u adminUnit) RemoveProject(key string) error {
	_, err := u.tx.Exec(`DELETE FROM projects WHERE key = ?`, key)
	return err
}

// RemoveFlowDaily — срезы cumulative flow уходят вместе с проектом.
func (u adminUnit) RemoveFlowDaily(key string) error {
	_, err := u.tx.Exec(`DELETE FROM flow_daily WHERE project = ?`, key)
	return err
}

func (u adminUnit) DropChecklistProject(key string) error { return dropChecklistProject(u.tx, key) }

func (u adminUnit) DropBoardSettings(key string) error { return dropBoardSettings(u.tx, key) }

// Процессы.

func (u adminUnit) Workflow(id int64) (*workflow.Workflow, bool, error) {
	return workflowRepo{u.q}.Workflow(id)
}

func (u adminUnit) DefaultWorkflowID() (int64, error) { return workflowRepo{u.q}.DefaultWorkflowID() }

func (u adminUnit) ProjectWorkflowID(project string) (int64, bool, error) {
	return workflowRepo{u.q}.ProjectWorkflowID(project)
}

func (u adminUnit) WorkflowIDs() ([]int64, error) { return workflowRepo{u.q}.WorkflowIDs() }

func (u adminUnit) StatusCounts(wid int64, archived bool) (map[string]int, error) {
	return StatusCounts(u.q, wid, archived)
}

func (u adminUnit) ProjectStatusCounts(project string) (map[string]int, error) {
	rows, err := u.q.Query(`SELECT status, COUNT(*) FROM tasks WHERE project = ? GROUP BY status`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		counts[k] = n
	}
	return counts, nil
}

func (u adminUnit) WorkflowNameTaken(name string, except int64) (bool, error) {
	var n int
	u.q.QueryRow(`SELECT COUNT(*) FROM workflows WHERE name = ? AND id <> ?`, name, except).Scan(&n)
	return n > 0, nil
}

func (u adminUnit) ArchivedIn(wid int64, statuses []string) ([]issue.Ref, error) {
	w := archivedInWhere(wid, statuses)
	return refsTx(u.q, w.SQL(), w.Args()...)
}

func (u adminUnit) MovableTasks(status string, scope issue.MoveScope) ([]issue.MovableTask, error) {
	q := movableQuery(status, scope)
	rows, err := u.q.Query(q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.MovableTask
	for rows.Next() {
		var r issue.MovableTask
		var done sql.NullString
		if err := rows.Scan(&r.ID, &done); err != nil {
			return nil, err
		}
		if done.Valid {
			r.DoneAt = &done.String
		}
		out = append(out, r)
	}
	return out, nil
}

func (u adminUnit) ClosedSprintOf(task int64) (string, bool, error) {
	var name string
	err := u.q.QueryRow(`SELECT sp.name FROM tasks t JOIN sprints sp ON sp.id = t.sprint WHERE t.id = ? AND sp.state = 'closed'`, task).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

func (u adminUnit) InsertWorkflow(name string) (int64, error) {
	return InsertID(u.tx, `INSERT INTO workflows(name, created_at, updated_at) VALUES (?,?,?)`, name, u.s.Stamp(), u.s.Stamp())
}

func (u adminUnit) WriteStatuses(wid int64, ss []workflow.WStatus, tr []workflow.Transition) error {
	return writeStatuses(u.tx, wid, ss, tr)
}

func (u adminUnit) UpsertStatuses(wid int64, ss []workflow.WStatus) error {
	return upsertStatuses(u.tx, wid, ss)
}

func (u adminUnit) RenameWorkflow(id int64, name string) error {
	_, err := u.tx.Exec(`UPDATE workflows SET name = ?, updated_at = ? WHERE id = ?`, name, u.s.Stamp(), id)
	return err
}

func (u adminUnit) RemoveWorkflow(id int64) error {
	_, err := u.tx.Exec(`DELETE FROM workflows WHERE id = ?`, id)
	return err
}

func (u adminUnit) SetProjectWorkflow(project string, wid int64) error {
	_, err := u.tx.Exec(`UPDATE projects SET workflow_id = ? WHERE key = ?`, wid, project)
	return err
}

func (u adminUnit) SetStatus(task int64, status string, doneAt *string) error {
	var done any
	if doneAt != nil {
		done = *doneAt
	}
	_, err := u.tx.Exec(`UPDATE tasks SET status = ?, done_at = ?, updated_at = ? WHERE id = ?`, status, done, u.s.Stamp(), task)
	return err
}

func (u adminUnit) DetachSprint(task int64) error {
	_, err := u.tx.Exec(`UPDATE tasks SET sprint = NULL WHERE id = ?`, task)
	return err
}

func (u adminUnit) Step(name string) error {
	if migrationHook != nil {
		return migrationHook(name)
	}
	return nil
}

// Метки.

func (u adminUnit) LabelRow(key string) (issue.LabelRow, bool, error) {
	row := issue.LabelRow{Key: key}
	err := u.q.QueryRow(`SELECT name, color, description FROM labels WHERE key = ?`, key).Scan(&row.Name, &row.Color, &row.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	return row, err == nil, err
}

func (u adminUnit) LabelKeys() ([]string, error) {
	return StringList(u.q, `SELECT key FROM labels ORDER BY key`)
}

func (u adminUnit) LabelNames() ([]issue.LabelRow, error) {
	rows, err := u.q.Query(`SELECT key, name FROM labels`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.LabelRow
	for rows.Next() {
		var l issue.LabelRow
		if err := rows.Scan(&l.Key, &l.Name); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (u adminUnit) LabelTasks(key string, archived bool) ([]int64, error) {
	rows, err := u.q.Query(`SELECT tt.task_id FROM task_tags tt JOIN task_state st ON st.task_id = tt.task_id
		WHERE tt.tag = ? AND st.project_archived = ? ORDER BY tt.task_id`, key, archived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (u adminUnit) InsertLabel(key, name, color, description string) error {
	_, err := u.tx.Exec(`INSERT INTO labels(key, name, color, description, created_at) VALUES (?,?,?,?,?)`,
		key, name, color, description, u.s.Stamp())
	return err
}

func (u adminUnit) InsertQuickLabel(key string) error {
	_, err := u.tx.Exec(`INSERT INTO labels(key, name, created_at) VALUES (?,?,?)`, key, key, u.s.Stamp())
	return err
}

func (u adminUnit) SaveLabel(key, name, color, description string) error {
	_, err := u.tx.Exec(`UPDATE labels SET name = ?, color = ?, description = ? WHERE key = ?`, name, color, description, key)
	return err
}

func (u adminUnit) Retag(task int64, from, into string) error {
	if _, err := u.tx.Exec(`INSERT INTO task_tags(task_id, tag) VALUES (?, ?) ON CONFLICT DO NOTHING`, task, into); err != nil {
		return err
	}
	_, err := u.tx.Exec(`DELETE FROM task_tags WHERE task_id = ? AND tag = ?`, task, from)
	return err
}

func (u adminUnit) RemoveTag(task int64, tag string) error {
	_, err := u.tx.Exec(`DELETE FROM task_tags WHERE task_id = ? AND tag = ?`, task, tag)
	return err
}

func (u adminUnit) RemoveLabel(key string) error {
	_, err := u.tx.Exec(`DELETE FROM labels WHERE key = ?`, key)
	return err
}

// Настройки проекта.

func (u adminUnit) ChecklistFieldKeys() ([]string, error) {
	fs, err := LoadChecklistFields(u.q)
	if err != nil {
		return nil, err
	}
	return SortedKeys(fs), nil
}

func (u adminUnit) ChecklistViews(project string) (map[string]issue.ChecklistView, error) {
	fs, err := LoadChecklistFields(u.q)
	if err != nil {
		return nil, err
	}
	return checklistViews(fs, project), nil
}

func (u adminUnit) PutChecklist(field, project string, c issue.ChecklistCfg) error {
	fs, err := LoadChecklistFields(u.tx)
	if err != nil {
		return err
	}
	f := fs[field]
	if f == nil {
		return fmt.Errorf("checklist field %q not found: the scenario must have checked it", field)
	}
	if err := f.set(project, c); err != nil {
		return err
	}
	return f.save(u.tx)
}

// BoardCfg читает настройку доски проекта в текущей транзакции.
func (u adminUnit) BoardCfg(project string) (issue.BoardCfg, error) {
	set, err := loadBoardSettings(u.tx)
	if err != nil {
		return issue.BoardCfg{}, err
	}
	return set[project].cfg(), nil
}

// PutBoardSettings кладёт настройку проекта в fields.config строкой типа settings.
func (u adminUnit) PutBoardSettings(project string, c issue.BoardCfg) error {
	tx := u.tx
	if _, err := tx.Exec(`INSERT INTO fields(key, name, type, config) VALUES ('` + fieldBoardSettings + `', 'Board', 'settings', '{"projects":{}}') ON CONFLICT (key) DO NOTHING`); err != nil {
		return err
	}
	var raw string
	if err := tx.QueryRow(`SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&raw); err != nil {
		return err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return err
	}
	projects := map[string]json.RawMessage{}
	if p, ok := m["projects"]; ok {
		if err := json.Unmarshal(p, &projects); err != nil {
			return err
		}
	}
	b, _ := json.Marshal(c)
	projects[project] = b
	m["projects"], _ = json.Marshal(projects)
	out, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE fields SET config = ? WHERE key = ?`, string(out), fieldBoardSettings)
	return err
}

// writeStatuses переписывает статусы и переходы процесса. Удалённые
// статусы к этому моменту уже без карточек.
func writeStatuses(tx *sql.Tx, wid int64, ss []workflow.WStatus, tr []workflow.Transition) error {
	if _, err := tx.Exec(`DELETE FROM workflow_transitions WHERE workflow_id = ?`, wid); err != nil {
		return err
	}
	keys := make([]string, len(ss))
	for i, st := range ss {
		keys[i] = st.Key
	}
	del := deleteStatusesQuery(wid, keys)
	if _, err := tx.Exec(del.SQL(), del.Args()...); err != nil {
		return err
	}
	for i, st := range ss {
		if _, err := tx.Exec(`INSERT INTO workflow_statuses(workflow_id, key, label, color, category, wip, waits_owner, queue, pos) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(workflow_id, key) DO UPDATE SET label = excluded.label, color = excluded.color,
				category = excluded.category, wip = excluded.wip, waits_owner = excluded.waits_owner, queue = excluded.queue, pos = excluded.pos`,
			wid, st.Key, st.Label, st.Color, st.Category, st.WIP, st.WaitsOwner, st.Queue, i); err != nil {
			return err
		}
	}
	for _, t := range tr {
		if _, err := tx.Exec(`INSERT INTO workflow_transitions(workflow_id, from_key, to_key) VALUES (?,?,?)`, wid, t.From, t.To); err != nil {
			return err
		}
	}
	return nil
}

func upsertStatuses(tx *sql.Tx, wid int64, ss []workflow.WStatus) error {
	// pos временно уводится за пределы, чтобы новые статусы встали рядом со
	// старыми без конфликтов; окончательный порядок пишет writeStatuses.
	for i, st := range ss {
		if _, err := tx.Exec(`INSERT INTO workflow_statuses(workflow_id, key, label, color, category, wip, waits_owner, queue, pos) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(workflow_id, key) DO UPDATE SET label = excluded.label, color = excluded.color,
				category = excluded.category, wip = excluded.wip, waits_owner = excluded.waits_owner, queue = excluded.queue`,
			wid, st.Key, st.Label, st.Color, st.Category, st.WIP, st.WaitsOwner, st.Queue, 1000+i); err != nil {
			return err
		}
	}
	return nil
}

func archivedInWhere(wid int64, statuses []string) sqlq.Frag {
	return sqlq.Cat(sqlq.Const(`st.workflow_id = `), sqlq.Arg(wid),
		sqlq.Const(` AND st.project_archived AND t.status IN (`), sqlq.In(statuses), sqlq.Const(`)`))
}

func movableQuery(status string, scope issue.MoveScope) sqlq.Frag {
	cond := sqlq.Cat(sqlq.Const(`st.workflow_id = `), sqlq.Arg(scope.Workflow))
	if scope.Project != "" {
		cond = sqlq.Cat(sqlq.Const(`t.project = `), sqlq.Arg(scope.Project))
	}
	return sqlq.Cat(sqlq.Const(`SELECT t.id, t.done_at FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE t.status = `), sqlq.Arg(status), sqlq.Const(` AND NOT st.project_archived AND `), cond)
}

func deleteStatusesQuery(wid int64, keys []string) sqlq.Frag {
	return sqlq.Cat(sqlq.Const(`DELETE FROM workflow_statuses WHERE workflow_id = `), sqlq.Arg(wid),
		sqlq.Const(` AND key NOT IN (`), sqlq.In(keys), sqlq.Const(`)`))
}
