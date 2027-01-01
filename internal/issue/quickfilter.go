package issue

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// An empty Project is a filter of the whole workspace.
type QuickFilter struct {
	ID          int64  `json:"id"`
	Project     string `json:"-"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	JQL         string `json:"jql"` // statuses as numbers, as in saved filters
}

// Numbers are never reused, so a link to a deleted filter cannot switch on another.
type QuickBook struct {
	Next      int64                     `json:"next"`
	Workspace []*QuickFilter            `json:"workspace,omitempty"`
	Projects  map[string][]*QuickFilter `json:"projects,omitempty"`
}

func (b *QuickBook) List(project string) []*QuickFilter {
	list := b.Workspace
	if project != "" {
		list = b.Projects[project]
	}
	for _, f := range list {
		f.Project = project
	}
	return list
}

func (b *QuickBook) put(project string, list []*QuickFilter) {
	switch {
	case project == "":
		b.Workspace = list
	case len(list) == 0:
		delete(b.Projects, project)
	default:
		if b.Projects == nil {
			b.Projects = map[string][]*QuickFilter{}
		}
		b.Projects[project] = list
	}
}

func (b *QuickBook) find(id int64) (*QuickFilter, bool) {
	scopes := []string{""}
	for k := range b.Projects {
		scopes = append(scopes, k)
	}
	for _, p := range scopes {
		for _, f := range b.List(p) {
			if f.ID == id {
				return f, true
			}
		}
	}
	return nil, false
}

type QuickRepo interface {
	QuickBook(ctx context.Context) (*QuickBook, error)
	// Only what discloses nothing hidden (as for saved filters); the query is narrowed to the reader's statuses.
	VisibleQuick(ctx context.Context, fs []*QuickFilter) ([]*QuickFilter, error)
	ShowJQL(ctx context.Context, jql string) string
}

type QuickTx interface {
	QuickRepo
	PutQuickBook(ctx context.Context, b *QuickBook) error
	StoreJQL(ctx context.Context, jql string) (string, error)
	Sorts(ctx context.Context, jql string) (bool, error)
}

// A nil field means unchanged; name and query are required on create.
type QuickInput struct {
	Name        *string
	Description *string
	JQL         *string
	Position    *int // from zero, within its scope
	Author      string
}

const (
	QuickMax         = 30
	quickNameMax     = 40
	quickDescMax     = 200
	quickAuditPrefix = "quick filter"
)

func checkQuickName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", i18n.Invalid("err.quick.empty_name")
	}
	if n := utf8.RuneCountInString(v); n > quickNameMax {
		return "", i18n.Invalid("err.quick.name_long", n)
	}
	return v, nil
}

func checkQuickDesc(v string) (string, error) {
	v = strings.TrimSpace(v)
	if n := utf8.RuneCountInString(v); n > quickDescMax {
		return "", i18n.Invalid("err.quick.desc_long", n)
	}
	return v, nil
}

func checkQuickJQL(ctx context.Context, tx QuickTx, project, v string) (typed, stored string, err error) {
	typed = strings.TrimSpace(v)
	if typed == "" {
		return "", "", i18n.Invalid("err.filter.empty_query")
	}
	if stored, err = tx.StoreJQL(ctx, typed); err != nil {
		return "", "", err
	}
	sorts, err := tx.Sorts(ctx, typed)
	if err != nil {
		return "", "", err
	}
	if sorts {
		return "", "", i18n.Invalid("err.quick.order_by")
	}
	// a saved filter the writer cannot see could be neither edited nor deleted
	seen, err := tx.VisibleQuick(ctx, []*QuickFilter{{Project: project, JQL: stored}})
	if err != nil {
		return "", "", err
	}
	if len(seen) == 0 {
		return "", "", i18n.Invalid("err.quick.hidden")
	}
	return typed, stored, nil
}

func nameFree(list []*QuickFilter, name string, id int64) error {
	for _, f := range list {
		if f.ID != id && strings.EqualFold(f.Name, name) {
			return i18n.Conflict("err.quick.exists", f.Name)
		}
	}
	return nil
}

func quickWrite(ctx context.Context, r AdminRepo, project string, fn func(AdminTx, QuickTx, *QuickBook) error) error {
	return r.Write(ctx, func(atx AdminTx) error {
		if project != "" {
			if err := CheckProjectWritable(ctx, atx, project); err != nil {
				return err
			}
		}
		tx := atx.QuickTx()
		b, err := tx.QuickBook(ctx)
		if err != nil {
			return err
		}
		if err := fn(atx, tx, b); err != nil {
			return err
		}
		return tx.PutQuickBook(ctx, b)
	})
}

func quickAudit(ctx context.Context, atx AdminTx, author string, id int64, e i18n.M) error {
	return atx.Audit(ctx, author, quickAuditPrefix+":"+strconv.FormatInt(id, 10), e)
}

func quickScope(project string) any {
	if project == "" {
		return i18n.Key("au.w.workspace")
	}
	return project
}

func CreateQuick(ctx context.Context, r AdminRepo, project string, in QuickInput) (int64, error) {
	if in.Name == nil || in.JQL == nil {
		return 0, i18n.Invalid("err.filter.need_name_jql")
	}
	name, err := checkQuickName(*in.Name)
	if err != nil {
		return 0, err
	}
	desc := ""
	if in.Description != nil {
		if desc, err = checkQuickDesc(*in.Description); err != nil {
			return 0, err
		}
	}
	var id int64
	err = quickWrite(ctx, r, project, func(atx AdminTx, tx QuickTx, b *QuickBook) error {
		typed, stored, err := checkQuickJQL(ctx, tx, project, *in.JQL)
		if err != nil {
			return err
		}
		list := b.List(project)
		if len(list) >= QuickMax {
			return i18n.Invalid("err.quick.too_many", QuickMax)
		}
		if err := nameFree(list, name, 0); err != nil {
			return err
		}
		b.Next++
		id = b.Next
		at := len(list)
		if in.Position != nil {
			at = min(max(*in.Position, 0), len(list))
		}
		b.put(project, slices.Insert(list, at, &QuickFilter{ID: id, Name: name, Description: desc, JQL: stored}))
		return quickAudit(ctx, atx, in.Author, id, Ev("au.quick_added", name, quickScope(project), typed))
	})
	return id, err
}

// The number is looked up with the scope, as the service checks rights by it before the call.
func UpdateQuick(ctx context.Context, r AdminRepo, project string, id int64, in QuickInput) error {
	return quickWrite(ctx, r, project, func(atx AdminTx, tx QuickTx, b *QuickBook) error {
		list := b.List(project)
		at := slices.IndexFunc(list, func(f *QuickFilter) bool { return f.ID == id })
		if at < 0 {
			return i18n.NotFound("err.nf.quick_filter", id)
		}
		f, changed := list[at], false
		if in.Name != nil {
			name, err := checkQuickName(*in.Name)
			if err != nil {
				return err
			}
			if err := nameFree(list, name, id); err != nil {
				return err
			}
			changed = changed || name != f.Name
			f.Name = name
		}
		if in.Description != nil {
			desc, err := checkQuickDesc(*in.Description)
			if err != nil {
				return err
			}
			changed = changed || desc != f.Description
			f.Description = desc
		}
		if in.JQL != nil {
			_, stored, err := checkQuickJQL(ctx, tx, project, *in.JQL)
			if err != nil {
				return err
			}
			changed = changed || stored != f.JQL
			f.JQL = stored
		}
		if in.Position != nil {
			to := min(max(*in.Position, 0), len(list)-1)
			if to != at {
				changed = true
				list = slices.Insert(slices.Delete(list, at, at+1), to, f)
			}
		}
		if !changed {
			return nil
		}
		b.put(project, list)
		return quickAudit(ctx, atx, in.Author, id, Ev("au.quick_changed", f.Name, quickScope(project)))
	})
}

func DeleteQuick(ctx context.Context, r AdminRepo, project string, id int64, author string) error {
	return quickWrite(ctx, r, project, func(atx AdminTx, _ QuickTx, b *QuickBook) error {
		list := b.List(project)
		at := slices.IndexFunc(list, func(f *QuickFilter) bool { return f.ID == id })
		if at < 0 {
			return i18n.NotFound("err.nf.quick_filter", id)
		}
		name := list[at].Name
		b.put(project, slices.Delete(list, at, at+1))
		return quickAudit(ctx, atx, author, id, Ev("au.quick_deleted", name, quickScope(project)))
	})
}

// The caller decides about a hidden project.
func QuickScopeOf(ctx context.Context, r QuickRepo, id int64) (project string, err error) {
	b, err := r.QuickBook(ctx)
	if err != nil {
		return "", err
	}
	f, ok := b.find(id)
	if !ok {
		return "", i18n.NotFound("err.nf.quick_filter", id)
	}
	return f.Project, nil
}

// The examples are ordinary filters; deleted ones do not come back.
func SeedQuick(ctx context.Context, tx QuickTx, project string) error {
	b, err := tx.QuickBook(ctx)
	if err != nil {
		return err
	}
	lang := i18n.LangOfCtx(ctx)
	var list []*QuickFilter
	for _, ex := range [][2]string{{"qf.ex_bugs", "type = bug"}, {"qf.ex_blocked", "is:blocked"}, {"qf.ex_urgent", "priority in (P0, P1)"}} {
		b.Next++
		list = append(list, &QuickFilter{ID: b.Next, Name: i18n.Tr(lang, ex[0]), JQL: ex[1]})
	}
	b.put(project, list)
	return tx.PutQuickBook(ctx, b)
}

func DropQuick(ctx context.Context, tx QuickTx, project string) error {
	b, err := tx.QuickBook(ctx)
	if err != nil {
		return err
	}
	if _, ok := b.Projects[project]; !ok {
		return nil
	}
	b.put(project, nil)
	return tx.PutQuickBook(ctx, b)
}
