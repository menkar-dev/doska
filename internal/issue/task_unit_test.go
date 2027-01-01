package issue

import (
	"context"
	"slices"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

type accTasks struct {
	byID  map[int64]string
	looks int
}

func (a *accTasks) Assignee(context.Context, int64) (string, int64, error) { return "", 0, nil }
func (a *accTasks) AuthorID(context.Context, int64) (int64, error)         { return 0, nil }
func (a *accTasks) ParentOf(context.Context, int64) (int64, error)         { return 0, nil }
func (a *accTasks) TaskLabel(context.Context, int64) string                { return "" }

func (a *accTasks) ProjectOf(_ context.Context, id int64) (string, bool, error) {
	a.looks++
	p, ok := a.byID[id]
	return p, ok, nil
}

type accRights struct {
	scoped          bool
	visible, writes map[string]bool
}

func (r accRights) Scoped(context.Context) bool             { return r.scoped }
func (r accRights) CanSee(_ context.Context, p string) bool { return r.visible[p] }
func (r accRights) Writer(context.Context) *Principal {
	if !r.scoped {
		return nil
	}
	return legacyPrincipal(r.visible, r.writes)
}

func legacyPrincipal(see, write map[string]bool) *Principal {
	roles := map[string]string{}
	for p, ok := range see {
		if ok {
			roles[p] = RoleViewer
		}
	}
	for p, ok := range write {
		if ok {
			roles[p] = RoleEditor
		}
	}
	return &Principal{Roles: roles}
}

func newAccess(scoped bool) (TaskAccess, *accTasks) {
	tasks := &accTasks{byID: map[int64]string{1: "a", 2: "ro", 3: "hidden"}}
	rights := accRights{scoped: scoped,
		visible: map[string]bool{"a": true, "ro": true, "b": true, "rb": true},
		writes:  map[string]bool{"a": true, "b": true}}
	resolve := func(_ context.Context, ref string) (int64, error) {
		switch ref {
		case "A-1":
			return 1, nil
		case "RO-2":
			return 2, nil
		}
		return 0, i18n.NotFound("err.nf.issue_key", ref)
	}
	return TaskAccess{Tasks: tasks, Rights: rights, Resolve: resolve}, tasks
}

func okOr(err error) string {
	if err == nil {
		return ""
	}
	return code(err)
}

// The order of refusals is part of the contract.
func TestTaskAccessRefusalOrder(t *testing.T) {
	ctx := context.Background()
	acc, _ := newAccess(true)
	cases := map[string]struct {
		err  error
		want string
	}{
		"запись в свой проект":              {acc.CheckWrite(ctx, "a", 1, []int64{1, 0}), ""},
		"невидимый проект раньше родителя":  {acc.CheckWrite(ctx, "nope", 3, nil), "err.nf.project"},
		"читатель в проекте":                {acc.CheckWrite(ctx, "ro", 0, nil), "err.forbidden.perm"},
		"родитель невидим":                  {acc.CheckWrite(ctx, "a", 3, nil), "err.nf.issue_id"},
		"родитель раньше блокеров":          {acc.CheckWrite(ctx, "a", 2, []int64{3}), "err.forbidden.task_perm"},
		"блокер читателя":                   {acc.CheckWrite(ctx, "a", 0, []int64{1, 2}), "err.forbidden.task_perm"},
		"нет блокера":                       {acc.CheckWrite(ctx, "a", 0, []int64{99}), "err.nf.issue_id"},
		"правка: сначала задача":            {acc.CheckUpdate(ctx, 3, Patch{Project: str("ro")}), "err.nf.issue_id"},
		"правка: проект назначения":         {acc.CheckUpdate(ctx, 1, Patch{Project: str("ro")}), "err.forbidden.perm"},
		"правка: пустой проект не цель":     {acc.CheckUpdate(ctx, 1, Patch{Project: str(" ")}), ""},
		"правка: родитель читателя":         {acc.CheckUpdate(ctx, 1, Patch{Parent: str("RO-2")}), "err.forbidden.task_perm"},
		"правка: неизвестный родитель":      {acc.CheckTargets(ctx, Patch{Parent: str("X-9")}), "err.nf.issue_key"},
		"правка: снятие родителя":           {acc.CheckTargets(ctx, Patch{Parent: str("")}), ""},
		"пакет: первая невидимая отклоняет": {acc.CheckIDs(ctx, []string{PermEdit}, 1, 3, 2), "err.nf.issue_id"},
	}
	for name, c := range cases {
		if got := okOr(c.err); got != c.want {
			t.Errorf("%s: код %q, ждали %q (%v)", name, got, c.want, c.err)
		}
	}
}

func TestTaskAccessFreeWithoutPrincipal(t *testing.T) {
	ctx := context.Background()
	acc, tasks := newAccess(false)
	for name, err := range map[string]error{
		"создание": acc.CheckWrite(ctx, "ro", 3, []int64{3, 99}),
		"правка":   acc.CheckUpdate(ctx, 99, Patch{Project: str("ro"), Parent: str("X-9")}),
		"пакет":    acc.CheckIDs(ctx, []string{PermEdit}, 3, 99),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if tasks.looks != 0 {
		t.Errorf("без принципала задачу искали %d раз", tasks.looks)
	}
}

type batchRepo struct {
	TaskRepo
	got []*Task
	f   TaskFilter
}

func (r *batchRepo) List(_ context.Context, f TaskFilter) ([]*Task, error) {
	r.f = f
	return r.got, nil
}

func TestBatchedTasks(t *testing.T) {
	ctx := context.Background()
	repo := &batchRepo{got: []*Task{{ID: 3}, {ID: 1}}}
	out, err := BatchedTasks(ctx, repo, []int64{1, 2, 3}, false, &BatchOut{})
	if err != nil || len(out) != 2 || out[0].ID != 1 || out[1].ID != 3 {
		t.Fatalf("порядок и пропуск: %v %v", out, err)
	}
	if !slices.Equal(repo.f.IDs, []int64{1, 2, 3}) {
		t.Errorf("фильтр: %v", repo.f)
	}
	prev := []*Task{{ID: 9}}
	repo.f = TaskFilter{}
	if out, _ := BatchedTasks(ctx, repo, []int64{1}, true, &BatchOut{Preview: prev}); len(out) != 1 || out[0].ID != 9 || repo.f.IDs != nil {
		t.Errorf("пробный прогон читает свою транзакцию, а не репозиторий: %v", out)
	}
}
