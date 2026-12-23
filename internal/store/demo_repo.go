package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/demo"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Демо-проект пишется мимо правил: его история задним числом, а сценарии пишут только «сейчас». Всё — одной
// транзакцией, и всё созданное записано в demo_state.manifest, чтобы удаление забрало ровно это.

type demoRepo struct{ s *Store }

// DemoRepo — установка и удаление демо.
func (s *Store) DemoRepo() issue.DemoRepo { return demoRepo{s} }

type demoManifest struct {
	Project  string   `json:"project"`
	Workflow int64    `json:"workflow"`
	Sprints  []int64  `json:"sprints"`
	Filters  []int64  `json:"filters"`
	Labels   []string `json:"labels"`
	Users    []int64  `json:"users"`
	Tasks    []int64  `json:"tasks"`
}

func demoRead(ctx context.Context, q Querier) (state string, m demoManifest, err error) {
	var raw string
	err = q.QueryRowContext(ctx, `SELECT state, manifest FROM demo_state WHERE id = 1`).Scan(&state, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", m, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &m)
	}
	return state, m, err
}

func (r demoRepo) DemoState(ctx context.Context) (issue.DemoState, error) {
	state, m, err := demoRead(ctx, r.s.DB)
	return issue.DemoState{State: state, Project: m.Project, Sprints: m.Sprints, Tasks: m.Tasks}, err
}

func (r demoRepo) HasOtherProjects(ctx context.Context, except string) (bool, error) {
	return otherProjects(ctx, r.s.DB, except)
}

func otherProjects(ctx context.Context, q Querier, except string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE key <> ? AND archived_at IS NULL`, except).Scan(&n)
	return n > 0, err
}

// demoApart — спринты демо, когда на доске есть и свои проекты: выборки по всей доске их пропускают. nil — отделять
// нечего.
func demoApart(ctx context.Context, q Querier) (map[int64]bool, error) {
	state, m, err := demoRead(ctx, q)
	if err != nil || state != issue.DemoInstalled {
		return nil, err
	}
	others, err := otherProjects(ctx, q, m.Project)
	if err != nil || !others {
		return nil, err
	}
	out := make(map[int64]bool, len(m.Sprints))
	for _, id := range m.Sprints {
		out[id] = true
	}
	return out, nil
}

func (r demoRepo) write(ctx context.Context, tx *sql.Tx, state string, m demoManifest) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO demo_state(id, state, manifest, at) VALUES (1, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET state = excluded.state, manifest = excluded.manifest, at = excluded.at`,
		state, string(b), r.s.Stamp())
	return err
}

// demoInsert — состояние одной установки.
type demoInsert struct {
	s       *Store
	tx      *sql.Tx
	set     *demo.Set
	m       demoManifest
	owner   string
	wid     int64
	ids     map[string]int64 // ref → задача
	version map[string]int64
	sprints []int64 // номер спринта − 1 → id
	names   []string
	status  map[string]demo.Status
}

func (r demoRepo) InstallDemo(ctx context.Context, set *demo.Set, author string, auto bool) (issue.DemoState, error) {
	var out issue.DemoState
	// Файл вложения ставится под тем же замком, что и загрузки: уборка не должна счесть его осиротевшим.
	if r.s.Files != nil {
		r.s.Files.pub.Lock()
		defer r.s.Files.pub.Unlock()
	}
	err := r.s.Write(ctx, func(tx Tx) error {
		state, m, err := demoRead(ctx, tx)
		if err != nil {
			return err
		}
		if auto {
			if state != issue.DemoPending {
				return nil
			}
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM projects) + (SELECT COUNT(*) FROM tasks)`).Scan(&n); err != nil {
				return err
			}
			if n > 0 || set == nil {
				_, err := tx.ExecContext(ctx, `DELETE FROM demo_state`)
				return err
			}
		} else if state == issue.DemoInstalled {
			return issue.ErrDemoInstalled(m.Project)
		}
		ins := &demoInsert{s: r.s, tx: tx, set: set, owner: Owner(), ids: map[string]int64{}, version: map[string]int64{},
			status: map[string]demo.Status{}}
		for _, s := range set.Workflow.Statuses {
			ins.status[s.Key] = s
		}
		for _, step := range []func(context.Context) error{ins.workflow, ins.users, ins.project, ins.labels, ins.versions,
			ins.sprintRows, ins.tasks, ins.links, ins.sprintMembers, ins.history, ins.attachments, ins.rest} {
			if err := step(ctx); err != nil {
				return err
			}
		}
		if err := ins.notifications(ctx, auto); err != nil {
			return err
		}
		if err := (auditTx{tx: tx, stamp: r.s.Stamp}).Audit(ctx, authorOr(author), issue.ProjectSubject(ins.m.Project), issue.DemoAudit(false)); err != nil {
			return err
		}
		if err := r.write(ctx, tx, issue.DemoInstalled, ins.m); err != nil {
			return err
		}
		out = issue.DemoState{State: issue.DemoInstalled, Project: ins.m.Project, Sprints: ins.m.Sprints}
		return nil
	})
	return out, err
}

func (d *demoInsert) exists(ctx context.Context, query string, args ...any) (bool, error) {
	var n int
	err := d.tx.QueryRowContext(ctx, query, args...).Scan(&n)
	return n > 0, err
}

// freeName — base или base с номером, которого ещё нет по query (один параметр — имя).
func (d *demoInsert) freeName(ctx context.Context, query, base, sep string) (string, error) {
	name := base
	for i := 2; ; i++ {
		taken, err := d.exists(ctx, query, name)
		if err != nil || !taken {
			return name, err
		}
		name = base + sep + strconv.Itoa(i)
	}
}

func (d *demoInsert) workflow(ctx context.Context) error {
	wf := d.set.Workflow
	name, err := d.freeName(ctx, `SELECT COUNT(*) FROM workflows WHERE name = ?`, wf.Name, " ")
	if err != nil {
		return err
	}
	now := d.s.Stamp()
	d.wid, err = InsertID(ctx, d.tx, `INSERT INTO workflows(name, created_at, updated_at) VALUES (?,?,?)`, name, now, now)
	if err != nil {
		return err
	}
	d.m.Workflow = d.wid
	for i, s := range wf.Statuses {
		var wip any
		if s.WIP > 0 {
			wip = s.WIP
		}
		if _, err := d.tx.ExecContext(ctx, `INSERT INTO workflow_statuses(workflow_id, key, label, color, category, wip, waits_owner, queue, pos)
			VALUES (?,?,?,?,?,?,?,?,?)`, d.wid, s.Key, s.Label, s.Color, s.Category, wip, s.WaitsOwner, s.Queue, i); err != nil {
			return err
		}
	}
	for _, s := range wf.Statuses {
		for _, to := range wf.Transitions[s.Key] {
			if _, err := d.tx.ExecContext(ctx, `INSERT INTO workflow_transitions(workflow_id, from_key, to_key) VALUES (?,?,?)`, d.wid, s.Key, to); err != nil {
				return err
			}
		}
	}
	return nil
}

// users заводит выдуманных людей и агентов без паролей и токенов; имя уже занято — чужая учётка не трогается.
func (d *demoInsert) users(ctx context.Context) error {
	for _, u := range d.set.Users {
		have, err := d.exists(ctx, `SELECT COUNT(*) FROM users WHERE username = ? OR author = ?`, u.Name, u.Name)
		if err != nil || have {
			if err != nil {
				return err
			}
			continue
		}
		id, err := InsertID(ctx, d.tx, `INSERT INTO users(username, author, kind, name, role, created_at) VALUES (?,?,?,?,'member',?)`,
			u.Name, u.Name, u.Kind, u.Title, d.s.Stamp())
		if err != nil {
			return err
		}
		d.m.Users = append(d.m.Users, id)
	}
	return nil
}

func (d *demoInsert) project(ctx context.Context) error {
	p := d.set.Project
	key, err := d.freeName(ctx, `SELECT COUNT(*) FROM projects WHERE key = ?`, p.Key, "-")
	if err != nil {
		return err
	}
	others, retired, err := projectRepo{q: d.tx, d: d.s.Dialect}.UsedPrefixes(ctx, key)
	if err != nil {
		return err
	}
	taken := append(others, retired...)
	prefix := p.Prefix
	for i := 2; slices.Contains(taken, prefix); i++ {
		prefix = p.Prefix + strconv.Itoa(i)
	}
	name, err := d.freeName(ctx, `SELECT COUNT(*) FROM projects WHERE name = ?`, p.Name, " ")
	if err != nil {
		return err
	}
	d.m.Project = key
	if _, err := d.tx.ExecContext(ctx, `INSERT INTO projects(key, name, color, workflow_id, created_at, prefix) VALUES (?,?,?,?,?,?)`,
		key, name, p.Color, d.wid, d.set.Tasks[0].Created.UTC().Format(TimeLayout), prefix); err != nil {
		return err
	}
	// Настоящие агенты в участники не добавляются: демо-задачи не должны выглядеть для них работой.
	if err := addKindMembers(ctx, d.tx, key, issue.KindOwner, issue.RoleKeyAdministrator); err != nil {
		return err
	}
	for _, id := range d.m.Users {
		if _, err := d.tx.ExecContext(ctx, `INSERT INTO project_role_members(project, subject_kind, subject, role) VALUES (?, 'user', ?, ?)
			ON CONFLICT DO NOTHING`, key, strconv.FormatInt(id, 10), issue.RoleKeyDeveloper); err != nil {
			return err
		}
	}
	return syncLegacyMembers(ctx, d.tx)
}

func (d *demoInsert) labels(ctx context.Context) error {
	for _, l := range d.set.Labels {
		have, err := d.exists(ctx, `SELECT COUNT(*) FROM labels WHERE key = ?`, l.Key)
		if err != nil || have {
			if err != nil {
				return err
			}
			continue
		}
		if _, err := d.tx.ExecContext(ctx, `INSERT INTO labels(key, name, color, description, created_at) VALUES (?,?,?,'',?)`,
			l.Key, l.Name, l.Color, d.s.Stamp()); err != nil {
			return err
		}
		d.m.Labels = append(d.m.Labels, l.Key)
	}
	return nil
}

func (d *demoInsert) versions(ctx context.Context) error {
	for _, v := range d.set.Versions {
		status, released := "unreleased", any(nil)
		if !v.ReleasedAt.IsZero() {
			status, released = "released", v.ReleasedAt.UTC().Format(TimeLayout)
		}
		id, err := InsertID(ctx, d.tx, `INSERT INTO versions(project, name, description, start_date, release_date, status, released_at, created_at)
			VALUES (?,?,?,?,?,?,?,?)`, d.m.Project, v.Name, v.Description, v.Start, v.Release, status, released, d.s.Stamp())
		if err != nil {
			return err
		}
		d.version[v.Ref] = id
	}
	return nil
}

func (d *demoInsert) sprintRows(ctx context.Context) error {
	// Рядом с настоящими проектами или своим идущим спринтом демо не занимает единственный активный: ждёт запланированным.
	busy, err := d.exists(ctx, `SELECT COUNT(*) FROM sprints WHERE state = 'active'`)
	if err != nil {
		return err
	}
	if !busy {
		if busy, err = otherProjects(ctx, d.tx, d.m.Project); err != nil {
			return err
		}
	}
	for _, sp := range d.set.Sprints {
		name, err := d.freeName(ctx, `SELECT COUNT(*) FROM sprints WHERE name = ?`, sp.Name, " #")
		if err != nil {
			return err
		}
		state := "closed"
		var started, completed, committed, scope any = sp.Started.UTC().Format(TimeLayout), nil, sp.Committed, nil
		switch {
		case sp.Closed:
			completed, scope = sp.Completed.UTC().Format(TimeLayout), sp.Scope
		case busy:
			state, started, committed = "planned", nil, nil
		default:
			state = "active"
		}
		id, err := InsertID(ctx, d.tx, `INSERT INTO sprints(name, goal, state, start_date, end_date, capacity, committed, started_at, completed_at, created_at, scope_points)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`, name, sp.Goal, state, sp.Start, sp.End, sp.Capacity, committed, started, completed,
			sp.Started.UTC().Format(TimeLayout), scope)
		if err != nil {
			return err
		}
		d.sprints, d.names = append(d.sprints, id), append(d.names, name)
		if state == "planned" {
			continue
		}
		for _, b := range sp.Burndown {
			if _, err := d.tx.ExecContext(ctx, `INSERT INTO sprint_burndown(sprint_id, day, scope, remaining) VALUES (?,?,?,?)`,
				id, b.Day, b.Scope, b.Remaining); err != nil {
				return err
			}
		}
	}
	d.m.Sprints = d.sprints
	return nil
}

func (d *demoInsert) tasks(ctx context.Context) error {
	var rank sql.NullString
	if err := d.tx.QueryRowContext(ctx, `SELECT rank FROM tasks ORDER BY `+d.s.Dialect.ByteOrder("rank")+` DESC LIMIT 1`).Scan(&rank); err != nil &&
		!errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ranks := issue.DemoRanks(rank.String, len(d.set.Tasks))
	for i, t := range d.set.Tasks {
		var sid int64
		if err := d.tx.QueryRowContext(ctx, `SELECT id FROM workflow_statuses WHERE workflow_id = ? AND key = ?`, d.wid, t.Status).Scan(&sid); err != nil {
			return fmt.Errorf("demo status %s: %w", t.Status, err)
		}
		var points, sprint, version, done, due, start any
		if t.Points > 0 {
			points = t.Points
		}
		if t.Sprint > 0 {
			sprint = d.sprints[t.Sprint-1]
		}
		if t.Version != "" {
			version = d.version[t.Version]
		}
		if !t.Done.IsZero() {
			done = t.Done.UTC().Format(TimeLayout)
		}
		if t.Due != "" {
			due = t.Due
		}
		if t.Start != "" {
			start = t.Start
		}
		custom := "{}"
		if len(t.DoD) > 0 {
			var items []issue.ChecklistItemState
			for k, c := range t.DoD {
				it := issue.ChecklistItemState{ID: "demo" + strconv.Itoa(k+1), Text: c.Text, Required: true, Done: c.Done}
				if c.Done {
					it.By = "sage-review"
				}
				items = append(items, it)
			}
			b, err := json.Marshal(map[string]any{"cf_dod": items})
			if err != nil {
				return err
			}
			custom = string(b)
		}
		id, err := InsertID(ctx, d.tx, `INSERT INTO tasks
			(title, description, status_id, project, priority, assignee, refs, due, points, rank, search, created_at, updated_at, done_at, type, seq, fix_version, sprint, start_date, custom)
			VALUES (?,?,?,?,?,?,'',?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			t.Title, t.Desc, sid, d.m.Project, t.Priority, t.Assignee, due, points, ranks[i],
			searchText(t.Title, t.Desc, "", d.m.Project), t.Created.UTC().Format(TimeLayout), t.Updated.UTC().Format(TimeLayout),
			done, t.Type, i+1, version, sprint, start, custom)
		if err != nil {
			return fmt.Errorf("demo task %s: %w", t.Ref, err)
		}
		d.ids[t.Ref] = id
		d.m.Tasks = append(d.m.Tasks, id)
		for _, l := range t.Labels {
			if _, err := d.tx.ExecContext(ctx, `INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, l); err != nil {
				return err
			}
		}
	}
	_, err := d.tx.ExecContext(ctx, `UPDATE projects SET next_seq = ? WHERE key = ?`, len(d.set.Tasks)+1, d.m.Project)
	return err
}

func (d *demoInsert) links(ctx context.Context) error {
	for _, l := range d.set.Links {
		src, dst := d.ids[l.From], d.ids[l.To]
		if l.Kind == "relates_to" && src > dst {
			src, dst = dst, src
		}
		if _, err := d.tx.ExecContext(ctx, `INSERT INTO task_links(kind, src, dst, created_at) VALUES (?,?,?,?)`, l.Kind, src, dst, d.s.Stamp()); err != nil {
			return err
		}
	}
	return nil
}

func (d *demoInsert) sprintMembers(ctx context.Context) error {
	for i, sp := range d.set.Sprints {
		if !sp.Closed {
			continue
		}
		for _, m := range sp.Members {
			var points any
			if m.Points > 0 {
				points = m.Points
			}
			if _, err := d.tx.ExecContext(ctx, `INSERT INTO sprint_tasks(sprint_id, task_id, points, category) VALUES (?,?,?,?)`,
				d.sprints[i], d.ids[m.Ref], points, m.Category); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *demoInsert) st(key string) St {
	return St{WF: d.wid, Key: key, Lab: d.status[key].Label}
}

func (d *demoInsert) sprintName(n int) string {
	if n == 0 {
		return "—"
	}
	return d.names[n-1]
}

// history пишет журнал всех задач в порядке времени: номера записей растут вместе с ним.
func (d *demoInsert) history(ctx context.Context) error {
	type rec struct {
		task *demo.Task
		e    demo.Entry
	}
	var all []rec
	for i := range d.set.Tasks {
		for _, e := range d.set.Tasks[i].Entries {
			all = append(all, rec{&d.set.Tasks[i], e})
		}
	}
	slices.SortStableFunc(all, func(a, b rec) int { return a.e.At.Compare(b.e.At) })
	for _, x := range all {
		id, at, who := d.ids[x.task.Ref], x.e.At.UTC().Format(TimeLayout), x.e.Author
		var ev i18n.M
		switch x.e.Kind {
		case demo.EvComment:
			if _, err := d.tx.ExecContext(ctx, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'comment', ?, ?, ?)`,
				id, who, x.e.Text, at); err != nil {
				return err
			}
			continue
		case demo.EvCreated:
			ev = issue.DemoCreated(x.task.Type, d.st(x.e.To))
		case demo.EvStatus:
			ev = issue.DemoMoved(d.st(x.e.From), d.st(x.e.To))
		case demo.EvSprint:
			ev = issue.DemoSprinted(d.sprintName(x.e.FromSprint), d.sprintName(x.e.ToSprint), x.e.FromSprint != 0)
		case demo.EvAttach:
			a, ok := d.set.Attachments[x.e.Text]
			if !ok || d.s.Files == nil {
				continue
			}
			ev = issue.DemoAttached(a.Name, int64(len(a.Data)))
		}
		if _, err := d.tx.ExecContext(ctx, `INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES (?, 'event', ?, ?, ?, ?, ?)`,
			id, who, evPlain(ev), at, ev.Key, marshalArgs(ctx, d.tx, ev.Args)); err != nil {
			return err
		}
	}
	return nil
}

func (d *demoInsert) attachments(ctx context.Context) error {
	if d.s.Files == nil {
		return nil
	}
	for _, t := range d.set.Tasks {
		a, ok := d.set.Attachments[t.Attach]
		if !ok {
			continue
		}
		st, err := d.s.Files.put(bytes.NewReader(a.Data))
		if err != nil {
			return err
		}
		if _, err := d.s.Files.publish(st); err != nil {
			return err
		}
		if _, err := d.tx.ExecContext(ctx, `INSERT INTO attachments(task_id, name, mime, size, sha256, author, created_at) VALUES (?,?,?,?,?,?,?)`,
			d.ids[t.Ref], a.Name, a.Mime, st.size, st.sum, "echo-qa", t.Created.UTC().Format(TimeLayout)); err != nil {
			return err
		}
	}
	return nil
}

// rest — списание времени, срезы потока, сохранённые фильтры и чек-лист проекта.
func (d *demoInsert) rest(ctx context.Context) error {
	for _, w := range d.set.Worklogs {
		if _, err := d.tx.ExecContext(ctx, `INSERT INTO worklogs(task_id, author, minutes, day, comment, created_at, delta_min) VALUES (?,?,?,?,?,?,0)`,
			d.ids[w.Ref], w.Who, w.Minutes, w.Day, w.Text, w.At.UTC().Format(TimeLayout)); err != nil {
			return err
		}
	}
	for _, f := range d.set.Flow {
		if _, err := d.tx.ExecContext(ctx, `INSERT INTO flow_daily(project, day, category, tasks, points, approx) VALUES (?,?,?,?,?,?)`,
			d.m.Project, f.Day, f.Category, f.Tasks, f.Points, false); err != nil {
			return err
		}
	}
	for _, f := range d.set.Filters {
		name, err := d.freeName(ctx, `SELECT COUNT(*) FROM saved_filters WHERE name = ?`, f.Name, " ")
		if err != nil {
			return err
		}
		now := d.s.Stamp()
		id, err := InsertID(ctx, d.tx, `INSERT INTO saved_filters(name, name_key, jql, author, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
			name, strings.ToLower(name), strings.ReplaceAll(f.JQL, "{project}", d.m.Project), f.Author, now, now)
		if err != nil {
			return err
		}
		d.m.Filters = append(d.m.Filters, id)
	}
	return demoChecklist(ctx, d.tx, d.m.Project, issue.ChecklistCfg{Enabled: true, Mode: d.set.ChecklistMode})
}

func demoChecklist(ctx context.Context, tx *sql.Tx, project string, cfg issue.ChecklistCfg) error {
	fs, err := LoadChecklistFields(ctx, tx)
	if err != nil {
		return err
	}
	f, ok := fs["cf_dod"]
	if !ok {
		return nil
	}
	if cfg.Mode == "" {
		if _, have := f.raw[project]; !have {
			return nil
		}
		delete(f.raw, project)
	} else if err := f.set(project, cfg); err != nil {
		return err
	}
	return f.save(ctx, tx)
}

// notifications: записи задним числом не должны будить никого. На новой доске владельцу остаются непрочитанными
// несколько комментариев — чтобы «Входящие» демо не были пустыми.
func (d *demoInsert) notifications(ctx context.Context, fresh bool) error {
	if _, err := d.tx.ExecContext(ctx, `DELETE FROM notifications WHERE task_id IN (SELECT id FROM tasks WHERE project = ?)`, d.m.Project); err != nil {
		return err
	}
	if !fresh {
		return nil
	}
	return notifyOwnerComments(ctx, d.tx, d.owner, d.m.Project)
}

// demoTx — снятие демо внутри единицы работы настроек; сам проект к этому времени удалён общим каскадом.
type demoTx struct {
	s  *Store
	tx *sql.Tx
}

func (t demoTx) DemoState(ctx context.Context) (issue.DemoState, error) {
	state, m, err := demoRead(ctx, t.tx)
	return issue.DemoState{State: state, Project: m.Project, Sprints: m.Sprints, Tasks: m.Tasks}, err
}

func (t demoTx) RemoveDemoRest(ctx context.Context) error {
	_, m, err := demoRead(ctx, t.tx)
	if err != nil {
		return err
	}
	exec := func(query string, args ...any) error {
		_, err := t.tx.ExecContext(ctx, query, args...)
		return err
	}
	for _, id := range m.Sprints {
		if err := exec(`DELETE FROM sprints WHERE id = ? AND NOT EXISTS
			(SELECT 1 FROM sprint_members m JOIN tasks t ON t.id = m.task_id WHERE m.sprint_id = ?)`, id, id); err != nil {
			return err
		}
	}
	for _, id := range m.Filters {
		if err := exec(`DELETE FROM saved_filters WHERE id = ?`, id); err != nil {
			return err
		}
	}
	for _, key := range m.Labels {
		if err := exec(`DELETE FROM labels WHERE key = ? AND NOT EXISTS (SELECT 1 FROM task_tags WHERE tag = ?)`, key, key); err != nil {
			return err
		}
	}
	// Процесс, ставший общим по умолчанию или взятый другим проектом, остаётся.
	if err := exec(`DELETE FROM workflows WHERE id = ? AND NOT COALESCE(is_default, FALSE)
		AND NOT EXISTS (SELECT 1 FROM projects WHERE workflow_id = ?)`, m.Workflow, m.Workflow); err != nil {
		return err
	}
	for _, id := range m.Users {
		if err := demoRemoveUser(ctx, t.tx, id); err != nil {
			return err
		}
	}
	if err := syncLegacyMembers(ctx, t.tx); err != nil {
		return err
	}
	return demoRepo{t.s}.write(ctx, t.tx, issue.DemoRemoved, demoManifest{})
}

func demoRemoveUser(ctx context.Context, tx *sql.Tx, id int64) error {
	var who string
	err := tx.QueryRowContext(ctx, `SELECT author FROM users WHERE id = ?`, id).Scan(&who)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	subject := strconv.FormatInt(id, 10)
	var used int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM tasks WHERE assignee = ?)
		+ (SELECT COUNT(*) FROM entries WHERE author = ?) + (SELECT COUNT(*) FROM worklogs WHERE author = ?)
		+ (SELECT COUNT(*) FROM attachments WHERE author = ?) + (SELECT COUNT(*) FROM saved_filters WHERE author = ?)
		+ (SELECT COUNT(*) FROM audit WHERE author = ?) + (SELECT COUNT(*) FROM watchers WHERE who = ?)
		+ (SELECT COUNT(*) FROM project_role_members WHERE subject_kind = 'user' AND subject = ?)
		+ (SELECT COUNT(*) FROM group_members WHERE user_id = ?) + (SELECT COUNT(*) FROM api_tokens WHERE user_id = ?)
		+ (SELECT COUNT(*) FROM users WHERE id = ? AND pw_hash <> '')`,
		who, who, who, who, who, who, who, subject, id, id, id).Scan(&used); err != nil || used > 0 {
		return err
	}
	for _, q := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM notifications WHERE who = ?`, who},
		{`DELETE FROM users WHERE id = ?`, id},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.arg); err != nil {
			return err
		}
	}
	return nil
}
