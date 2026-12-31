package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

func fieldDef(key, name, typ, config string, pos int, archived bool) (issue.FieldDef, error) {
	d := issue.FieldDef{Key: key, Name: name, Type: typ, Pos: pos, Archived: archived}
	if err := json.Unmarshal([]byte(config), &d.Config); err != nil {
		return d, fmt.Errorf("fields.config of %s: %w", key, err)
	}
	return d, nil
}

// decorateValues gives out the values of the fields that are on the screen of each issue.
func decorateValues(ctx context.Context, q Querier, tasks []*Task, defs []issue.FieldDef) error {
	var keys []string
	byKey := map[string]issue.FieldDef{}
	for _, d := range defs {
		if !d.Archived {
			keys = append(keys, d.Key)
			byKey[d.Key] = d
		}
	}
	if len(keys) == 0 {
		return nil
	}
	var rows []issue.ScreenRow
	read := false
	for _, t := range tasks {
		if t.Custom == "" || t.Custom == "{}" {
			continue
		}
		if !read {
			var err error
			if rows, err = (valueRepo{q}).ScreenRows(ctx); err != nil {
				return err
			}
			read = true
		}
		custom, err := issue.ParseCustom(t.Custom)
		if err != nil {
			return err
		}
		for _, k := range keys {
			v, ok := custom[k]
			if !ok || issue.FieldOff(rows, byKey[k], t.Project, t.Type) {
				continue
			}
			if t.Values == nil {
				t.Values = map[string]json.RawMessage{}
			}
			t.Values[k] = v
			if byKey[k].Type == issue.TypeText {
				t.TextValues = append(t.TextValues, k)
			}
		}
	}
	return nil
}

type valueRepo struct{ q Querier }

func (r valueRepo) Types(ctx context.Context) (issue.Types, error) { return ReadTypes(ctx, r.q) }

func (r valueRepo) ProjectTypes(ctx context.Context, project string) (issue.ProjectTypes, error) {
	return readProjectTypes(ctx, r.q, project)
}

func (r valueRepo) CustomFields(ctx context.Context) ([]issue.FieldDef, error) {
	_, defs, err := loadFields(ctx, r.q)
	return defs, err
}

func (r valueRepo) FieldPeople(ctx context.Context, project string) ([]issue.FieldPerson, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT u.author, u.name, u.disabled_at IS NOT NULL FROM users u
		WHERE u.id IN (SELECT m.user_id FROM project_role_members m WHERE m.project = ? AND m.user_id IS NOT NULL
			UNION SELECT g.user_id FROM project_role_members m JOIN group_members g ON g.group_key = m.group_key WHERE m.project = ?)
		ORDER BY u.id`, project, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.FieldPerson
	for rows.Next() {
		var p issue.FieldPerson
		if err := rows.Scan(&p.Author, &p.Name, &p.Disabled); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r valueRepo) ScreenRows(ctx context.Context) ([]issue.ScreenRow, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT project, issue_type, field, on_create, on_view, required, pos FROM field_config`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.ScreenRow
	for rows.Next() {
		var x issue.ScreenRow
		if err := rows.Scan(&x.Project, &x.Type, &x.Field, &x.OnCreate, &x.OnView, &x.Required, &x.Pos); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	simple, err := r.simpleProjects(ctx)
	for i := range out {
		out[i].Simple = simple
	}
	return out, err
}

func (r valueRepo) simpleProjects(ctx context.Context) ([]string, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT key FROM projects WHERE mode = 'simple'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

func (s *Store) ValueReads() issue.ValueReads { return valueRepo{s.DB} }

// CustomFieldDefs reads the definitions, archived ones included.
func CustomFieldDefs(ctx context.Context, q Querier) ([]issue.FieldDef, error) {
	return valueRepo{q}.CustomFields(ctx)
}

// FieldUsage counts the issues that hold a value of each field, by project.
func (s *Store) FieldUsage(ctx context.Context) (map[string]map[string]int, error) {
	q := `SELECT k, project, COUNT(*) FROM tasks, jsonb_object_keys(custom) AS k`
	vis, args := VisSQL(ctx, "project")
	if vis != "" {
		q += " WHERE " + vis
	}
	rows, err := s.DB.QueryContext(ctx, q+" GROUP BY k, project", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int{}
	for rows.Next() {
		var k, project string
		var n int
		if err := rows.Scan(&k, &project, &n); err != nil {
			return nil, err
		}
		if out[k] == nil {
			out[k] = map[string]int{}
		}
		out[k][project] = n
	}
	return out, rows.Err()
}

// fieldCache is what one operation has read of the dictionaries and of who may be named; the write lock keeps it true.
type fieldCache struct {
	loaded bool
	lists  map[string]*checklistField
	defs   []issue.FieldDef
	people map[string][]issue.FieldPerson
	screen []issue.ScreenRow
	asked  bool // screen is read
	types  issue.Types
	sets   map[string]issue.ProjectTypes
}

// dictionary reads the issue types once; a nil cache reads them every time.
func (c *fieldCache) dictionary(ctx context.Context, q Querier) (issue.Types, error) {
	if c == nil {
		return ReadTypes(ctx, q)
	}
	if c.types == nil {
		types, err := ReadTypes(ctx, q)
		if err != nil {
			return nil, err
		}
		c.types = types
	}
	return c.types, nil
}

func (c *fieldCache) load(ctx context.Context, q Querier) (err error) {
	if !c.loaded {
		c.lists, c.defs, err = loadFields(ctx, q)
		c.loaded = err == nil
	}
	return err
}

func (t taskTx) CustomFields(ctx context.Context) ([]issue.FieldDef, error) {
	err := t.known.load(ctx, t.q)
	return t.known.defs, err
}

func (t taskTx) ScreenRows(ctx context.Context) ([]issue.ScreenRow, error) {
	if !t.known.asked {
		rows, err := valueRepo{t.q}.ScreenRows(ctx)
		if err != nil {
			return nil, err
		}
		t.known.screen, t.known.asked = rows, true
	}
	return t.known.screen, nil
}

func (t taskTx) FieldPeople(ctx context.Context, project string) ([]issue.FieldPerson, error) {
	if p, ok := t.known.people[project]; ok {
		return p, nil
	}
	p, err := valueRepo{t.q}.FieldPeople(ctx, project)
	if err != nil {
		return nil, err
	}
	if t.known.people == nil {
		t.known.people = map[string][]issue.FieldPerson{}
	}
	t.known.people[project] = p
	return p, nil
}

type fieldTx struct {
	valueRepo
	tx    *sql.Tx
	stamp func() string
}

var _ issue.FieldTx = fieldTx{}

func (r fieldTx) FieldNames(ctx context.Context) (map[string]string, error) {
	rows, err := r.tx.QueryContext(ctx, `SELECT key, name FROM fields WHERE type <> 'settings'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, n string
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

func (r fieldTx) InsertField(ctx context.Context, d issue.FieldDef) error {
	cfg, err := json.Marshal(d.Config)
	if err != nil {
		return err
	}
	_, err = r.tx.ExecContext(ctx, `INSERT INTO fields(key, name, type, config, pos) VALUES (?, ?, ?, ?, ?)`,
		d.Key, d.Name, d.Type, string(cfg), d.Pos)
	return err
}

func (r fieldTx) SaveField(ctx context.Context, d issue.FieldDef) error {
	cfg, err := json.Marshal(d.Config)
	if err != nil {
		return err
	}
	var at any
	if d.Archived {
		at = r.stamp()
	}
	_, err = r.tx.ExecContext(ctx, `UPDATE fields SET name = ?, config = ?, pos = ?,
		archived_at = CASE WHEN ? = 0 THEN NULL ELSE COALESCE(archived_at, ?) END WHERE key = ?`,
		d.Name, string(cfg), d.Pos, flagInt(d.Archived), at, d.Key)
	return err
}

// In the history lines of a deleted field its key becomes "-<id>:<projects>", "-<id>:*" for a field of all projects:
// who may read them stays, the name of the key is free and opens nothing.
const goneMark = "-"

// goneRef tells the id and the readers of such a key.
func goneRef(key string) (id, projects string, ok bool) {
	if !strings.HasPrefix(key, goneMark) {
		return "", "", false
	}
	id, projects, ok = strings.Cut(key, ":")
	return id, projects, ok
}

func (r fieldTx) DeleteField(ctx context.Context, d issue.FieldDef) (int, error) {
	readers := "*"
	if d.Config.Limited {
		readers = strings.Join(d.Config.Projects, ",")
	}
	gone := goneMark + rand.Text() + ":" + readers
	err := r.rewriteFieldKeys(ctx, `"`+d.Key+`"`, func(k string) string {
		if k == d.Key {
			return gone
		}
		return k
	})
	if err != nil {
		return 0, err
	}
	n, err := r.dropCustom(ctx, d.Key)
	if err != nil {
		return 0, err
	}
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM field_config WHERE field = ?`, d.Key); err != nil {
		return 0, err
	}
	_, err = r.tx.ExecContext(ctx, `DELETE FROM fields WHERE key = ?`, d.Key)
	return n, err
}

func (r fieldTx) FieldValues(ctx context.Context, key string) ([]json.RawMessage, error) {
	rows, err := r.tx.QueryContext(ctx, `SELECT custom FROM tasks WHERE jsonb_exists(custom, ?)`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []json.RawMessage
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		custom, err := issue.ParseCustom(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, custom[key])
	}
	return out, rows.Err()
}

func (r fieldTx) DropScreenProject(ctx context.Context, project string) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM field_config WHERE project = ?`, project); err != nil {
		return err
	}
	defs, err := r.CustomFields(ctx)
	if err != nil {
		return err
	}
	for _, d := range defs {
		if i := slices.Index(d.Config.Projects, project); i >= 0 {
			d.Config.Projects = slices.Delete(d.Config.Projects, i, i+1)
			if err := r.SaveField(ctx, d); err != nil {
				return err
			}
		}
	}
	// a project made again with the key does not open the lines of a deleted field
	return r.rewriteFieldKeys(ctx, `"`+goneMark, func(k string) string {
		id, readers, ok := goneRef(k)
		if !ok || readers == "*" {
			return k
		}
		left := slices.DeleteFunc(strings.Split(readers, ","), func(p string) bool { return p == project })
		return id + ":" + strings.Join(left, ",")
	})
}

func (r fieldTx) ProjectKeys(ctx context.Context) ([]string, error) {
	rows, err := r.tx.QueryContext(ctx, `SELECT key FROM projects`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

// ReplaceScreen puts the rows of one scope instead of what it had.
func (r fieldTx) ReplaceScreen(ctx context.Context, project, typ string, rows []issue.ScreenRow) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM field_config WHERE project = ? AND issue_type = ?`, project, typ); err != nil {
		return err
	}
	for _, x := range rows {
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO field_config(project, issue_type, field, on_create, on_view, required, pos)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, project, typ, x.Field, x.OnCreate, x.OnView, x.Required, x.Pos); err != nil {
			return err
		}
	}
	return nil
}

func (r fieldTx) ReindexField(ctx context.Context, key string) error {
	rows, err := r.tx.QueryContext(ctx, `SELECT t.id, t.title, t.description, t.refs, COALESCE(t.project, ''), t.custom
		FROM tasks t WHERE jsonb_exists(t.custom, ?)`, key)
	if err != nil {
		return err
	}
	defer rows.Close()
	type doc struct {
		id                                  int64
		title, desc, refs, project, customs string
	}
	var docs []doc
	for rows.Next() {
		var x doc
		if err := rows.Scan(&x.id, &x.title, &x.desc, &x.refs, &x.project, &x.customs); err != nil {
			return err
		}
		docs = append(docs, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	var known fieldCache
	texts := make([]searchRow, 0, len(docs))
	for _, x := range docs {
		text, err := known.searchDoc(ctx, r.tx, x.title, x.desc, x.refs, x.project, x.customs)
		if err != nil {
			return err
		}
		texts = append(texts, searchRow{x.id, text})
	}
	return setSearchRows(ctx, r.tx, texts)
}

// searchDoc is searchText plus the values of the text fields that are not archived.
func (c *fieldCache) searchDoc(ctx context.Context, q Querier, title, desc, refs, project, custom string) (string, error) {
	text := searchText(title, desc, refs, project)
	if custom == "" || custom == "{}" {
		return text, nil
	}
	values, err := issue.ParseCustom(custom)
	if err != nil {
		return "", err
	}
	if err := c.load(ctx, q); err != nil {
		return "", err
	}
	for _, d := range c.defs {
		var v string
		if d.Type == issue.TypeText && !d.Archived && d.In(project) && json.Unmarshal(values[d.Key], &v) == nil {
			text += "\n" + strings.ToLower(v)
		}
	}
	return text, nil
}
