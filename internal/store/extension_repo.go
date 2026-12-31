package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// SetRules gives the writes of the board the rules of extensions.
func (s *Store) SetRules(r issue.RuleSource) { s.rules = r }

func (s *Store) ExtensionRepo() issue.ExtensionReads { return extensionRepo{s.DB} }

func (s *Store) ExtensionUnits() issue.ExtensionUnits { return extensionUnits{s} }

type extensionRepo struct{ q Querier }

type extensionUnits struct{ s *Store }

func (r extensionUnits) Write(ctx context.Context, fn func(issue.ExtensionTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(extensionTx{newTaskUnit(r.s, tx)}) })
}

type extensionTx struct{ taskUnit }

var (
	_ issue.ExtensionReads = extensionRepo{}
	_ issue.ExtensionTx    = extensionTx{}
)

func (r extensionRepo) Extensions(ctx context.Context) ([]*issue.ExtensionRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT e.id, e.current, e.disabled, e.fails, v.name, v.version, v.author, v.description
		FROM extensions e JOIN extension_versions v ON v.seq = e.current ORDER BY e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.ExtensionRow
	byID := map[string]*issue.ExtensionRow{}
	for rows.Next() {
		e := &issue.ExtensionRow{}
		if err := rows.Scan(&e.ID, &e.Current, &e.Disabled, &e.Fails, &e.Name, &e.Version, &e.Author, &e.Description); err != nil {
			return nil, err
		}
		out, byID[e.ID] = append(out, e), e
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	uses, err := r.q.QueryContext(ctx, `SELECT u.extension, p.key, p.name, p.color, u.strict FROM extension_projects u
		JOIN projects p ON p.key = u.project ORDER BY lower(p.name), p.key`)
	if err != nil {
		return nil, err
	}
	defer uses.Close()
	for uses.Next() {
		var id string
		var u issue.ExtensionUse
		if err := uses.Scan(&id, &u.Project, &u.Name, &u.Color, &u.Strict); err != nil {
			return nil, err
		}
		if e := byID[id]; e != nil {
			e.Uses = append(e.Uses, u)
		}
	}
	return out, uses.Err()
}

func (r extensionRepo) ExtensionDrafts(ctx context.Context) ([]*issue.ExtensionRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT e.id, v.name, v.version, v.author, v.description FROM extensions e
		JOIN extension_versions v ON v.seq = (SELECT MAX(x.seq) FROM extension_versions x WHERE x.extension = e.id)
		WHERE e.current = 0 ORDER BY e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.ExtensionRow
	for rows.Next() {
		e := &issue.ExtensionRow{}
		if err := rows.Scan(&e.ID, &e.Name, &e.Version, &e.Author, &e.Description); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r extensionRepo) ExtensionVersions(ctx context.Context, id string) ([]issue.ExtensionVersion, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT seq, extension, version, name, author, description, installed_at, installed_by
		FROM extension_versions WHERE extension = ? ORDER BY installed_at DESC, seq DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.ExtensionVersion
	for rows.Next() {
		var v issue.ExtensionVersion
		if err := rows.Scan(&v.Seq, &v.Extension, &v.Version, &v.Name, &v.Author, &v.Description, &v.InstalledAt, &v.InstalledBy); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r extensionRepo) ExtensionVersion(ctx context.Context, seq int64) (*issue.ExtensionVersion, error) {
	v := &issue.ExtensionVersion{}
	err := r.q.QueryRowContext(ctx, `SELECT seq, extension, version, name, author, description, installed_at, installed_by, package, checks
		FROM extension_versions WHERE seq = ?`, seq).Scan(&v.Seq, &v.Extension, &v.Version, &v.Name, &v.Author, &v.Description,
		&v.InstalledAt, &v.InstalledBy, &v.Package, &v.Checks)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, i18n.ErrNotFound
	}
	return v, err
}

func (r extensionRepo) ExtensionErrors(ctx context.Context, id string, limit int) ([]issue.ExtensionFailure, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT x.extension, x.at, COALESCE(x.task_id, 0), COALESCE(t.project, ''), t.seq, x.reason, x.args
		FROM extension_errors x LEFT JOIN tasks t ON t.id = x.task_id
		WHERE (CAST(? AS text) = '' OR x.extension = ?) ORDER BY x.id DESC LIMIT ?`, id, id, limit)
	if err != nil {
		return nil, err
	}
	var out []issue.ExtensionFailure
	type place struct {
		project string
		seq     sql.NullInt64
	}
	var places []place
	for rows.Next() {
		var f issue.ExtensionFailure
		var p place
		var key, args string
		if err := rows.Scan(&f.Extension, &f.At, &f.Task, &p.project, &p.seq, &key, &args); err != nil {
			rows.Close()
			return nil, err
		}
		a, err := unmarshalArgs(args)
		if err != nil {
			rows.Close()
			return nil, err
		}
		f.Reason = i18n.M{Key: key, Args: a}
		out, places = append(out, f), append(places, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// after the rows are closed: a base of one connection does not answer while they are open
	numbers := projectTx{projectRepo{q: r.q}, nil, nil}
	for i := range out {
		if p := places[i]; out[i].Task != 0 && p.seq.Valid {
			if out[i].Key, err = numbers.KeyOf(ctx, p.project, &p.seq.Int64); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (r extensionRepo) ExtensionSettings(ctx context.Context) ([]issue.ExtensionSetting, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT extension, project, key, value FROM extension_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.ExtensionSetting
	for rows.Next() {
		var v issue.ExtensionSetting
		if err := rows.Scan(&v.Extension, &v.Project, &v.Key, &v.Value); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (t extensionTx) SetExtensionSetting(ctx context.Context, id, project, key, value string) error {
	var err error
	if value != "" {
		_, err = t.tx.ExecContext(ctx, `INSERT INTO extension_settings(extension, project, key, value) VALUES (?, ?, ?, ?)
			ON CONFLICT (extension, project, key) DO UPDATE SET value = excluded.value`, id, project, key, value)
	} else {
		_, err = t.tx.ExecContext(ctx, `DELETE FROM extension_settings WHERE extension = ? AND project = ? AND key = ?`, id, project, key)
	}
	if err != nil {
		return err
	}
	return t.touch(ctx)
}

func (r extensionRepo) ExtensionRev(ctx context.Context) (int64, error) {
	var n int64
	err := r.q.QueryRowContext(ctx, `SELECT n FROM extension_rev`).Scan(&n)
	return n, err
}

func (t extensionTx) touch(ctx context.Context) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE extension_rev SET n = n + 1`)
	return err
}

func (t extensionTx) AddExtensionVersion(ctx context.Context, v issue.ExtensionVersion) (int64, error) {
	seq, err := t.SaveExtensionVersion(ctx, v)
	if err != nil {
		return 0, err
	}
	return seq, t.SetExtensionCurrent(ctx, v.Extension, seq)
}

// SaveExtensionVersion leaves the version in use as it is; an extension with none in use has current 0.
func (t extensionTx) SaveExtensionVersion(ctx context.Context, v issue.ExtensionVersion) (int64, error) {
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO extensions(id, created_at) VALUES (?, ?) ON CONFLICT DO NOTHING`, v.Extension, v.InstalledAt); err != nil {
		return 0, err
	}
	var seq int64
	err := t.tx.QueryRowContext(ctx, `INSERT INTO extension_versions(extension, version, name, author, description, package, installed_at, installed_by, checks)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING seq`, v.Extension, v.Version, v.Name, v.Author, v.Description, v.Package, v.InstalledAt, v.InstalledBy, v.Checks).Scan(&seq)
	return seq, err
}

// SetExtensionCurrent also starts the count of errors anew: they were of the former code.
func (t extensionTx) SetExtensionCurrent(ctx context.Context, id string, seq int64) error {
	if _, err := t.tx.ExecContext(ctx, `UPDATE extensions SET current = ?, fails = 0 WHERE id = ?`, seq, id); err != nil {
		return err
	}
	return t.touch(ctx)
}

func (t extensionTx) SetExtensionState(ctx context.Context, id, disabled string, fails int) error {
	if _, err := t.tx.ExecContext(ctx, `UPDATE extensions SET disabled = ?, fails = ? WHERE id = ?`, disabled, fails, id); err != nil {
		return err
	}
	return t.touch(ctx)
}

func (t extensionTx) CountExtensionErrors(ctx context.Context, id string, version int64, fails int) error {
	if _, err := t.tx.ExecContext(ctx, `UPDATE extensions SET fails = ? WHERE id = ? AND current = ?`, fails, id, version); err != nil {
		return err
	}
	return t.touch(ctx)
}

func (t extensionTx) TurnOffExtension(ctx context.Context, id string, version int64) (bool, error) {
	res, err := t.tx.ExecContext(ctx, `UPDATE extensions SET disabled = ? WHERE id = ? AND disabled = '' AND current = ?`,
		issue.ExtTurnedOff, id, version)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	return true, t.touch(ctx)
}

func (t extensionTx) RemoveExtension(ctx context.Context, id string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM extensions WHERE id = ?`, id); err != nil {
		return err
	}
	return t.touch(ctx)
}

func (t extensionTx) SetExtensionUse(ctx context.Context, id, project string, on, strict bool) error {
	var err error
	if on {
		_, err = t.tx.ExecContext(ctx, `INSERT INTO extension_projects(extension, project, strict) VALUES (?, ?, ?)
			ON CONFLICT (extension, project) DO UPDATE SET strict = excluded.strict`, id, project, strict)
	} else {
		_, err = t.tx.ExecContext(ctx, `DELETE FROM extension_projects WHERE extension = ? AND project = ?`, id, project)
	}
	if err != nil {
		return err
	}
	return t.touch(ctx)
}

// The log of errors is bounded for each extension.
const extensionErrorsKept = 100

func (t extensionTx) AddExtensionError(ctx context.Context, f issue.ExtensionFailure) error {
	var task any
	if f.Task != 0 {
		// the write it failed in may have been rolled back, and the issue with it
		var n int
		if err := t.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE id = ?`, f.Task).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			task = f.Task
		}
	}
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO extension_errors(extension, at, task_id, reason, args) VALUES (?, ?, ?, ?, ?)`,
		f.Extension, f.At, task, f.Reason.Key, marshalArgs(ctx, t.tx, f.Reason.Args)); err != nil {
		return err
	}
	_, err := t.tx.ExecContext(ctx, `DELETE FROM extension_errors WHERE extension = ? AND id <= (
		SELECT id FROM extension_errors WHERE extension = ? ORDER BY id DESC OFFSET ? LIMIT 1)`, f.Extension, f.Extension, extensionErrorsKept)
	return err
}

func (t extensionTx) NotifyAdmins(ctx context.Context, task, entry int64) error {
	names, err := StringList(ctx, t.tx, `SELECT username FROM users WHERE (role = 'admin' OR kind = 'owner') AND kind <> 'agent' AND disabled_at IS NULL`)
	if err != nil {
		return err
	}
	inbox := t.s.notificationTx(t.tx)
	for _, who := range names {
		if err := inbox.Mention(ctx, who, task, entry); err != nil {
			return err
		}
	}
	return nil
}

func ruleGit(ctx context.Context, q Querier, task int64, project string) (issue.RuleGit, error) {
	out := issue.RuleGit{Project: project}
	git := gitRepo{q}
	branches, _, err := git.TaskGit(ctx, task, project)
	if err != nil {
		return out, err
	}
	for _, b := range branches {
		out.Branches = append(out.Branches, b.Branch)
	}
	out.Pulls, err = git.TaskPulls(ctx, task, project)
	return out, err
}

func (u taskUnit) Extensions() issue.RuleSession {
	if u.tx == nil || u.s.session == nil {
		return nil
	}
	return u.s.session
}

func (u taskUnit) RuleGit(ctx context.Context, task int64, project string) (issue.RuleGit, error) {
	return ruleGit(ctx, u.q, task, project)
}

// PrefetchMarkedRuleGit reads for the issues that the next sprint will take.
func (r sprintUnits) PrefetchMarkedRuleGit(ctx context.Context) map[int64]issue.RuleGit {
	if r.s.rules == nil || !r.s.rules.Active() {
		return nil
	}
	marked, err := sprintRepo{r.s.DB}.NextMarked(ctx, false)
	if err != nil {
		return nil
	}
	ids := make([]int64, len(marked))
	for i, t := range marked {
		ids[i] = t.ID
	}
	return taskUnits{r.s}.PrefetchRuleGit(ctx, ids)
}

// PrefetchRuleGit reads outside the write lock. What it cannot read is read again inside.
func (r taskUnits) PrefetchRuleGit(ctx context.Context, ids []int64) map[int64]issue.RuleGit {
	if r.s.rules == nil || !r.s.rules.Active() {
		return nil
	}
	out := map[int64]issue.RuleGit{}
	for _, id := range ids {
		project, err := r.s.projectOfTask(ctx, id)
		if err != nil || !r.s.rules.Wants(project) {
			continue
		}
		if g, err := ruleGit(ctx, r.s.DB, id, project); err == nil {
			out[id] = g
		}
	}
	return out
}

// ruleFamily counts the subtasks of every project and names the parent of the same one only.
func ruleFamily(ctx context.Context, q Querier, task int64, parent *int64, project string) (issue.RuleFamily, error) {
	var out issue.RuleFamily
	var known any
	if parent != nil {
		known = *parent
	}
	err := q.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM task_links l JOIN task_state s ON s.task_id = l.dst
			WHERE l.kind = 'parent' AND l.src = ? AND s.category NOT IN (`+closedCategoriesSQL+`)),
		(SELECT COUNT(*) FROM task_links l JOIN task_state s ON s.task_id = l.src
			WHERE l.kind = 'blocks' AND l.dst = ? AND s.category NOT IN (`+closedCategoriesSQL+`)),
		COALESCE((SELECT NULLIF(p.prefix, '') || '-' || t.seq FROM tasks t JOIN projects p ON p.key = t.project
			WHERE t.id = COALESCE(CAST(? AS bigint), (SELECT src FROM task_links WHERE kind = 'parent' AND dst = ?)) AND t.project = ?), '')`,
		task, task, known, task, project).Scan(&out.SubtasksOpen, &out.BlockersOpen, &out.Parent)
	return out, err
}

func (u taskUnit) RuleFamily(ctx context.Context, task int64, parent *int64, project string) (issue.RuleFamily, error) {
	return ruleFamily(ctx, u.q, task, parent, project)
}

func (u taskUnit) RuleBoard() issue.RuleBoard {
	return issue.RuleBoard{Today: u.s.Today(), URL: u.s.BoardURL}
}
