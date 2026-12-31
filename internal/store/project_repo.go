package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/sqlq"
)

type projectRepo struct{ q Querier }

type projectTx struct {
	projectRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.ProjectRepo = projectRepo{}
	_ issue.ProjectTx   = projectTx{}
)

func (s *Store) ProjectRepo() issue.ProjectRepo { return projectRepo{q: s.DB} }

const projectSelect = `SELECT p.key, COALESCE(p.prefix, ''), p.name, p.color, p.workflow_id, w.name, p.archived_at,
			(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.project = p.key AND st.category NOT IN ('done', 'cancelled')),
			(SELECT COUNT(*) FROM tasks t WHERE t.project = p.key), p.mode FROM projects p JOIN workflows w ON w.id = p.workflow_id`

func (r projectRepo) Projects(ctx context.Context, includeArchived bool) ([]*issue.Project, error) {
	q := sqlq.Cat(sqlq.Const(projectSelect))
	if !includeArchived {
		q = sqlq.Cat(q, sqlq.Const(` WHERE p.archived_at IS NULL`))
	}
	q = sqlq.Cat(q, sqlq.Const(` ORDER BY p.archived_at IS NOT NULL, p.key`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*issue.Project{}
	for rows.Next() {
		var p issue.Project
		var arch sql.NullString
		if err := rows.Scan(&p.Key, &p.Prefix, &p.Name, &p.Color, &p.WorkflowID, &p.Workflow, &arch, &p.Open, &p.Total, &p.Mode); err != nil {
			return nil, err
		}
		p.Archived, p.ArchivedAt = arch.Valid, arch.String
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (r projectRepo) Project(ctx context.Context, key string) (*issue.Project, bool, error) {
	all, err := r.Projects(ctx, true)
	if err != nil {
		return nil, false, err
	}
	for _, p := range all {
		if p.Key == key {
			return p, true, nil
		}
	}
	return nil, false, nil
}

func (r projectRepo) ProjectState(ctx context.Context, key string) (archived, found bool, err error) {
	var arch sql.NullString
	err = r.q.QueryRowContext(ctx, `SELECT archived_at FROM projects WHERE key = ?`, key).Scan(&arch)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return arch.Valid, err == nil, err
}

func (r projectRepo) OpenProjectKeys(ctx context.Context) ([]string, error) {
	return StringList(ctx, r.q, `SELECT key FROM projects WHERE archived_at IS NULL ORDER BY key`)
}

func (r projectRepo) ProjectExists(ctx context.Context, key string) (bool, error) {
	var one int
	err := r.q.QueryRowContext(ctx, `SELECT 1 FROM projects WHERE key = ?`, key).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (r projectRepo) ProjectDetail(ctx context.Context, key string) (issue.ProjectDetail, bool, error) {
	var d issue.ProjectDetail
	var archived sql.NullString
	err := r.q.QueryRowContext(ctx, `SELECT name, color, COALESCE(prefix, ''), archived_at FROM projects WHERE key = ?`, key).
		Scan(&d.Name, &d.Color, &d.Prefix, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	d.Archived = archived.Valid
	return d, err == nil, err
}

func (r projectRepo) UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error) {
	if others, err = StringList(ctx, r.q, `SELECT prefix FROM projects WHERE prefix IS NOT NULL AND key <> ?`, key); err != nil {
		return nil, nil, err
	}
	// Свой прежний префикс проект может вернуть: номера в проекте не переиспользуются, старый ключ найдёт ту же задачу.
	retired, err = StringList(ctx, r.q, `SELECT pfx FROM (SELECT substr(k.key, 1, strpos(k.key, '-') - 1) AS pfx, t.project AS p
			FROM task_keys k JOIN tasks t ON t.id = k.task_id) x
		GROUP BY pfx HAVING pfx IS DISTINCT FROM (SELECT prefix FROM projects WHERE key = ?1)
			AND COUNT(CASE WHEN p IS DISTINCT FROM ?1 THEN 1 END) > 0`, key)
	return others, retired, err
}

func (r projectRepo) PrefixOwner(ctx context.Context, prefix, except string) (string, bool) {
	var other string
	err := r.q.QueryRowContext(ctx, `SELECT key FROM projects WHERE prefix = ? AND key <> ?`, prefix, except).Scan(&other)
	return other, err == nil
}

func (r projectRepo) ProjectTasks(ctx context.Context, project string, openOnly bool) ([]issue.Ref, error) {
	if openOnly {
		return refsTx(ctx, r.q, `t.project = ? AND st.category NOT IN ('done', 'cancelled')`, project)
	}
	return refsTx(ctx, r.q, `t.project = ?`, project)
}

func (r projectRepo) TaskLabels(ctx context.Context, ids []int64) string {
	return labelList(ctx, r.q, ids)
}

func (r projectRepo) OtherLinked(ctx context.Context, task int64, project string) ([]int64, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT CASE WHEN src = ? THEN dst ELSE src END FROM task_links WHERE src = ? OR dst = ?`, task, task, task)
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
		r.q.QueryRowContext(ctx, `SELECT project FROM tasks WHERE id = ?`, o).Scan(&op)
		if op != project {
			out = append(out, o)
		}
	}
	return out, nil
}

func (r projectRepo) ProjectTaskCount(ctx context.Context, project string) int {
	var n int
	r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE project = ?`, project).Scan(&n)
	return n
}

func (r projectTx) InsertProject(ctx context.Context, key, name, color string, wid int64, prefix string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO projects(key, name, color, workflow_id, created_at, prefix) VALUES (?,?,?,?,?,?)`,
		key, name, color, wid, r.stamp(), prefix)
	if err != nil {
		return err
	}
	return newProjectTypes(ctx, r.tx, key)
}

func (r projectTx) AddKindMembers(ctx context.Context, project, kind, role string) error {
	return addKindMembers(ctx, r.tx, project, kind, role)
}

func (r projectTx) PutUserMember(ctx context.Context, project, username, role string) (int64, error) {
	return putUserMember(ctx, r.tx, project, username, role)
}

func (r projectTx) SaveProject(ctx context.Context, key, name, color, prefix string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE projects SET name = ?, color = ?, prefix = ? WHERE key = ?`, name, color, prefix, key)
	return err
}

func (r projectTx) SetProjectWorkflow(ctx context.Context, project string, wid int64) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE projects SET workflow_id = ? WHERE key = ?`, wid, project)
	return err
}

func (r projectTx) SetMode(ctx context.Context, key, mode string, wid, full int64) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE projects SET mode = ?, workflow_id = ?, full_workflow_id = ? WHERE key = ?`,
		mode, wid, sql.NullInt64{Int64: full, Valid: full != 0}, key)
	return err
}

func (r projectTx) SetArchived(ctx context.Context, key string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE projects SET archived_at = ? WHERE key = ?`, r.stamp(), key)
	return err
}

func (r projectTx) Restore(ctx context.Context, key string) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `UPDATE projects SET archived_at = NULL WHERE key = ? AND archived_at IS NOT NULL`, key)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (r projectTx) RemoveProject(ctx context.Context, key string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM projects WHERE key = ?`, key)
	return err
}

func (r projectTx) RemoveFlowDaily(ctx context.Context, key string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM flow_daily WHERE project = ?`, key)
	return err
}

// {"projects": {"<KEY>": {"show_backlog": false}}}; нет записи — панель включена, группы развёрнуты.

const fieldBoardSettings = "ui_board"

type boardRec struct {
	ShowBacklog    *bool `json:"show_backlog"`
	CollapseGroups *bool `json:"collapse_groups"`
}

func (r projectRepo) BoardRecs(ctx context.Context) (map[string]issue.BoardRec, error) {
	var cfg string
	err := r.q.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&cfg)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]issue.BoardRec{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c struct {
		Projects map[string]boardRec `json:"projects"`
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		return nil, fmt.Errorf("fields.config of %s: %w", fieldBoardSettings, err)
	}
	out := make(map[string]issue.BoardRec, len(c.Projects))
	for k, v := range c.Projects {
		out[k] = issue.BoardRec{ShowBacklog: v.ShowBacklog, CollapseGroups: v.CollapseGroups}
	}
	return out, nil
}

// Новый проект с тем же ключом стартует с панелью.
func (r projectTx) DropBoardSettings(ctx context.Context, project string) error {
	var raw string
	err := r.tx.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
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
	if _, ok := projects[project]; !ok {
		return nil
	}
	delete(projects, project)
	m["projects"], _ = json.Marshal(projects)
	out, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = r.tx.ExecContext(ctx, `UPDATE fields SET config = ? WHERE key = ?`, string(out), fieldBoardSettings)
	return err
}

func (r projectTx) PutBoardSettings(ctx context.Context, project string, c issue.BoardCfg) error {
	tx := r.tx
	if _, err := tx.ExecContext(ctx, `INSERT INTO fields(key, name, type, config) VALUES ('`+fieldBoardSettings+`', 'Board', 'settings', '{"projects":{}}') ON CONFLICT (key) DO NOTHING`); err != nil {
		return err
	}
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&raw); err != nil {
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
	b, _ := json.Marshal(boardRec{ShowBacklog: &c.ShowBacklog, CollapseGroups: &c.CollapseGroups})
	projects[project] = b
	m["projects"], _ = json.Marshal(projects)
	out, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE fields SET config = ? WHERE key = ?`, string(out), fieldBoardSettings)
	return err
}

func (r projectRepo) BoardColumns(ctx context.Context, project string) ([]issue.BoardColumn, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT c.status, c.shown FROM board_columns c JOIN projects p ON p.key = c.project
		JOIN workflow_statuses s ON s.workflow_id = p.workflow_id AND s.key = c.status
		WHERE c.project = ? ORDER BY c.pos`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.BoardColumn
	for rows.Next() {
		var c issue.BoardColumn
		if err := rows.Scan(&c.Status, &c.Shown); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r projectTx) PutBoardColumns(ctx context.Context, project string, cols []issue.BoardColumn) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM board_columns WHERE project = ?`, project); err != nil {
		return err
	}
	for i, c := range cols {
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO board_columns(project, status, pos, shown) VALUES (?,?,?,?)`,
			project, c.Status, i, c.Shown); err != nil {
			return err
		}
	}
	return nil
}

// board_columns of the projects whose full workflow is the argument
const boardColumnsOfWorkflow = ` AND project IN (SELECT key FROM projects WHERE CASE WHEN mode = 'simple'
	THEN COALESCE(full_workflow_id, (SELECT id FROM workflows WHERE is_default)) ELSE workflow_id END = ?)`

func (r projectTx) RenameBoardColumns(ctx context.Context, wid int64, ren []issue.StatusRename) error {
	from := map[string]bool{}
	for _, x := range ren {
		from[x.From] = true
	}
	// a row left by a status that is gone would collide with the key taken over
	for _, x := range ren {
		if !from[x.To] {
			if _, err := r.tx.ExecContext(ctx, `DELETE FROM board_columns WHERE status = ?`+boardColumnsOfWorkflow, x.To, wid); err != nil {
				return err
			}
		}
	}
	// two steps through temporary keys, so that keys can be swapped
	for _, x := range ren {
		if _, err := r.tx.ExecContext(ctx, `UPDATE board_columns SET status = ? WHERE status = ?`+boardColumnsOfWorkflow,
			"_rename_"+strconv.FormatInt(x.ID, 10), x.From, wid); err != nil {
			return err
		}
	}
	for _, x := range ren {
		if _, err := r.tx.ExecContext(ctx, `UPDATE board_columns SET status = ? WHERE status = ?`+boardColumnsOfWorkflow,
			x.To, "_rename_"+strconv.FormatInt(x.ID, 10), wid); err != nil {
			return err
		}
	}
	return nil
}

func (r projectRepo) ChecklistFieldKeys(ctx context.Context) ([]string, error) {
	fs, err := LoadChecklistFields(ctx, r.q)
	if err != nil {
		return nil, err
	}
	return SortedKeys(fs), nil
}

func (r projectRepo) ChecklistViews(ctx context.Context, project string) (map[string]issue.ChecklistView, error) {
	fs, err := LoadChecklistFields(ctx, r.q)
	if err != nil {
		return nil, err
	}
	return checklistViews(fs, project), nil
}

func (r projectTx) PutChecklist(ctx context.Context, field, project string, c issue.ChecklistCfg) error {
	fs, err := LoadChecklistFields(ctx, r.tx)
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
	return f.save(ctx, r.tx)
}

// Новый проект с тем же ключом не должен унаследовать включённый список.
func (r projectTx) DropChecklistProject(ctx context.Context, project string) error {
	fs, err := LoadChecklistFields(ctx, r.tx)
	if err != nil {
		return err
	}
	for _, f := range fs {
		if _, ok := f.raw[project]; !ok {
			continue
		}
		delete(f.raw, project)
		if err := f.save(ctx, r.tx); err != nil {
			return err
		}
	}
	return nil
}

func (r projectTx) NextSeq(ctx context.Context, project string) (*int64, error) {
	if project == "" {
		return nil, nil
	}
	var n int64
	if err := r.q.QueryRowContext(ctx, `SELECT next_seq FROM projects WHERE key = ?`, project).Scan(&n); err != nil {
		return nil, err
	}
	if _, err := r.tx.ExecContext(ctx, `UPDATE projects SET next_seq = ? WHERE key = ?`, n+1, project); err != nil {
		return nil, err
	}
	return &n, nil
}

// Назад номер не двигается.
func (r projectTx) SetNextNumber(ctx context.Context, project string, n int64) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE projects SET next_seq = ? WHERE key = ? AND next_seq < ?`, n, project, n)
	return err
}

func (r projectRepo) KeyOf(ctx context.Context, project string, seq *int64) (string, error) {
	var prefix string
	if project != "" {
		if err := r.q.QueryRowContext(ctx, `SELECT COALESCE(prefix, '') FROM projects WHERE key = ?`, project).Scan(&prefix); err != nil {
			return "", err
		}
	}
	return taskKey(prefix, seq), nil
}

func (s *Store) newHiddenView(ctx context.Context) (*hiddenView, error) {
	h := &hiddenView{s: s, ctx: ctx, pref: map[string]bool{}, seen: map[string]bool{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT key, prefix FROM projects`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, pfx string
		if err := rows.Scan(&k, &pfx); err != nil {
			return nil, err
		}
		if canSee(ctx, k) {
			h.pref[strings.ToUpper(pfx)] = true
		} else {
			h.hidden = append(h.hidden, strings.ToLower(k))
		}
	}
	return h, rows.Err()
}

// Ошибка и для невидимого проекта.
func ProjectKeyByRef(ctx context.Context, q Querier, ref string) (string, error) {
	var key string
	err := q.QueryRowContext(ctx, `SELECT key FROM projects WHERE key = ulower(?1) OR prefix = upper(?1) OR ulower(name) = ulower(?1)`, ref).Scan(&key)
	if err == nil && !canSee(ctx, key) {
		return "", hiddenProject(ref)
	}
	return key, err
}

// И по прежнему ключу видимой задачи.
func (s *Store) PrefixKnown(ctx context.Context, prefix string) bool {
	var n int
	// #nosec G202 -- AndVis: ключи проектов проверенного вида
	err := s.DB.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM projects WHERE prefix = ?`+AndVis(ctx, "key")+`) +
		(SELECT COUNT(*) FROM task_keys k JOIN tasks t ON t.id = k.task_id WHERE k.key LIKE ?`+AndVis(ctx, "t.project")+`)`, prefix, prefix+"-%").Scan(&n)
	return err == nil && n > 0
}

func onlyVisible(ctx context.Context, keys []string) []string {
	out := keys[:0:0]
	for _, k := range keys {
		if canSee(ctx, k) {
			out = append(out, k)
		}
	}
	return out
}

func ProjectKeysHint(ctx context.Context, q Querier) string {
	vs, _ := StringList(ctx, q, `SELECT key FROM projects ORDER BY key COLLATE "C"`)
	return OptStr(strings.Join(onlyVisible(ctx, vs), ", "))
}
