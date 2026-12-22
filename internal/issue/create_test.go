package issue

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// fakeTx записывает вызовы и отдаёт процесс из двух статусов; нереализованный метод падает на nil-интерфейсе.
type fakeTx struct {
	Tx
	calls []string
	wf    *workflow.Workflow
}

func (f *fakeTx) ProjectWritable(context.Context, string) error {
	f.calls = append(f.calls, "project")
	return nil
}
func (f *fakeTx) ProjectWorkflowID(context.Context, string) (int64, bool, error) {
	f.calls = append(f.calls, "workflow")
	return f.wf.ID, true, nil
}
func (f *fakeTx) DefaultWorkflowID(ctx context.Context) (int64, error) {
	f.calls = append(f.calls, "workflow")
	return f.wf.ID, nil
}
func (f *fakeTx) Workflow(context.Context, int64) (*workflow.Workflow, bool, error) {
	return f.wf, true, nil
}
func (f *fakeTx) Author(a string) string { return a }

type fakeRepo struct {
	Repo
	tx      *fakeTx
	checked bool
}

func (r *fakeRepo) CheckWrite(context.Context, string, int64, []int64) error {
	r.checked = true
	return nil
}
func (r *fakeRepo) Write(_ context.Context, fn func(Tx) error) error { return fn(r.tx) }

func newRepo() *fakeRepo {
	return &fakeRepo{tx: &fakeTx{wf: &workflow.Workflow{Name: "t", Statuses: []workflow.WStatus{
		{Key: "backlog", Label: "Backlog", Category: "backlog"},
		{Key: "done", Label: "Done", Category: "done"},
	}}}}
}

func code(err error) string { return i18n.ErrKey(err) }

// Поля проверяются раньше обращений к процессу, а статус не из бэклога отказ до чтения версий и спринтов.
func TestCreateRefusalOrder(t *testing.T) {
	cases := []struct {
		name string
		n    NewTask
		key  string
		seen []string
	}{
		{"title", NewTask{}, "err.task.empty_title", nil},
		{"status", NewTask{Title: "a", Status: "done"}, "err.task.create_backlog", []string{"project", "workflow"}},
		{"unknown status", NewTask{Title: "a", Status: "nope"}, "err.wf.status_unknown", []string{"project", "workflow"}},
		{"priority", NewTask{Title: "a", Priority: "x"}, "err.task.priority", []string{"project", "workflow"}},
		{"value", NewTask{Title: "a", Value: ptr(6)}, "err.task.value", []string{"project", "workflow"}},
		{"span", NewTask{Title: "a", Start: "2026-02-01", Due: "2026-01-01"}, "err.task.start_after_due", []string{"project", "workflow"}},
	}
	for _, c := range cases {
		r := newRepo()
		_, _, err := Create(context.Background(), r, c.n)
		if err == nil || code(err) != c.key {
			t.Errorf("%s: ключ %q (%v), ждали %q", c.name, code(err), err, c.key)
		}
		if !r.checked {
			t.Errorf("%s: права проверяются до единицы работы", c.name)
		}
		if !slices.Equal(r.tx.calls, c.seen) {
			t.Errorf("%s: обращения %v, ждали %v", c.name, r.tx.calls, c.seen)
		}
	}
}

func TestCreateStopsOnAccessDenied(t *testing.T) {
	denied := errors.New("denied")
	r := &denyRepo{err: denied}
	if _, _, err := Create(context.Background(), r, NewTask{Title: "a"}); !errors.Is(err, denied) {
		t.Fatalf("%v", err)
	}
}

type denyRepo struct {
	Repo
	err error
}

func (d *denyRepo) CheckWrite(context.Context, string, int64, []int64) error { return d.err }
func (d *denyRepo) CheckUpdate(context.Context, int64, Patch) error          { return d.err }
func (d *denyRepo) CheckTargets(context.Context, Patch) error                { return d.err }
func (d *denyRepo) CheckIDs(context.Context, []string, ...int64) error                 { return d.err }

func ptr(v int) *int { return &v }

// Пакет не знает ни хранилища, ни SQL: иначе тесты store не смогли бы его импортировать.
func TestIssueImportsNoStorage(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	for _, p := range files {
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			path := strings.Trim(im.Path.Value, `"`)
			if path == "database/sql" || strings.HasSuffix(path, "/internal/store") || strings.HasSuffix(path, "/internal/service") {
				t.Errorf("%s импортирует %s", p, path)
			}
		}
	}
}
