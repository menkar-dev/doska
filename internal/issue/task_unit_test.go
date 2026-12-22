package issue

import (
	"context"
	"slices"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// accTasks — проекты задач по номеру; обращения считаются: без принципала их быть не должно.
type accTasks struct {
	byID  map[int64]string
	looks int
}

func (a *accTasks) ProjectOf(_ context.Context, id int64) (string, bool, error) {
	a.looks++
	p, ok := a.byID[id]
	return p, ok, nil
}

// accRights — принципал в памяти: что видно и что можно писать.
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

// legacyPrincipal — принципал на прежних ролях: видимый — читатель, пишущий — редактор.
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

// okOr — код отказа; пусто, если отказа нет.
func okOr(err error) string {
	if err == nil {
		return ""
	}
	return code(err)
}

// Порядок отказов — часть контракта: проект, затем родитель, затем блокеры; в правке — задача, затем цели.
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

// Без принципала (токен, внутренний вызов) права не проверяются и задачу не ищут.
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

// unitLog — вызовы репозиториев единицы работы по именам: так видно, куда scope раздаёт методы Tx.
type unitLog struct{ calls []string }

func (l *unitLog) add(s string) { l.calls = append(l.calls, s) }

type unitTasks struct {
	TaskTx
	log *unitLog
}

func (u unitTasks) ParentOf(context.Context, int64) (int64, error) {
	u.log.add("tasks.ParentOf")
	return 7, nil
}
func (u unitTasks) Category(context.Context, int64) (string, error) {
	u.log.add("tasks.Category")
	return "done", nil
}
func (u unitTasks) TaskLabel(context.Context, int64) string { u.log.add("tasks.TaskLabel"); return "T" }
func (u unitTasks) NextRank(context.Context) (string, error) {
	u.log.add("tasks.NextRank")
	return "r", nil
}

type unitLinks struct {
	LinkTx
	log *unitLog
}

type unitProjects struct {
	ProjectNumbers
	log *unitLog
}

func (u unitProjects) NextSeq(context.Context, string) (*int64, error) {
	u.log.add("projects.NextSeq")
	n := int64(5)
	return &n, nil
}

func (u unitProjects) KeyOf(context.Context, string, *int64) (string, error) {
	u.log.add("projects.KeyOf")
	return "P-5", nil
}

type unitVersions struct {
	VersionNames
	log *unitLog
}

func (u unitVersions) VersionName(context.Context, int64) string {
	u.log.add("versions.VersionName")
	return "1.0"
}

type unitSprints struct {
	TaskSprints
	log *unitLog
}

func (u unitSprints) SprintName(context.Context, int64) string {
	u.log.add("sprints.SprintName")
	return "S"
}

type fakeUnit struct{ log *unitLog }

func (f fakeUnit) Tasks() TaskTx                     { return unitTasks{log: f.log} }
func (f fakeUnit) Workflows() WorkflowReader         { return nil }
func (f fakeUnit) Projects() ProjectNumbers          { return unitProjects{log: f.log} }
func (f fakeUnit) Versions() VersionNames            { return unitVersions{log: f.log} }
func (f fakeUnit) Sprints() TaskSprints              { return unitSprints{log: f.log} }
func (f fakeUnit) Labels() LabelTx                   { return nil }
func (f fakeUnit) Links() LinkTx                     { return unitLinks{log: f.log} }
func (f fakeUnit) Checklists() Lists                 { return nil }
func (f fakeUnit) Emit(context.Context, Event) error { return nil }
func (f fakeUnit) Stamp() string                     { return "2026-12-01T10:00:00.000Z" }
func (f fakeUnit) Audit(context.Context, string, string, i18n.M) error {
	f.log.add("audit")
	return nil
}

// Tx собирается из репозиториев: методы, которые есть и у задач, и у связей, идут в репозиторий задач,
// сквозной номер и ключ — в проекты, имя версии — в версии, имя спринта — в спринты.
func TestScopeRoutesToRepositories(t *testing.T) {
	ctx := context.Background()
	log := &unitLog{}
	tx := NewScope(fakeUnit{log})
	if p, _ := tx.ParentOf(ctx, 1); p != 7 {
		t.Errorf("ParentOf ушёл не в репозиторий задач: %d", p)
	}
	if l := tx.TaskLabel(ctx, 1); l != "T" {
		t.Errorf("TaskLabel ушёл не в репозиторий задач: %q", l)
	}
	if c, _ := tx.Category(ctx, 1); c != "done" {
		t.Errorf("Category — чтение задач: %q", c)
	}
	seq, _ := tx.NextSeq(ctx, "p")
	key, _ := tx.KeyOf(ctx, "p", seq)
	if *seq != 5 || key != "P-5" {
		t.Errorf("номер и ключ: %v %q", seq, key)
	}
	if tx.VersionName(ctx, 1) != "1.0" || tx.SprintName(ctx, 1) != "S" {
		t.Error("имя версии и спринта идут в свои репозитории")
	}
	if tx.Stamp() != "2026-12-01T10:00:00.000Z" || tx.Author("") != "api" || tx.Author("owner") != Owner() {
		t.Error("штамп времени и подпись автора")
	}
	if tx.RankOverflow("abc") || !tx.RankOverflow("0123456789abcdefg") {
		t.Error("RankOverflow — правило ранга")
	}
	want := []string{"tasks.ParentOf", "tasks.TaskLabel", "tasks.Category", "projects.NextSeq", "projects.KeyOf", "versions.VersionName", "sprints.SprintName"}
	if !slices.Equal(log.calls, want) {
		t.Errorf("вызовы репозиториев: %v, ждали %v", log.calls, want)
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

// Итог пакета: пробный прогон отдаёт задачи из своей транзакции, настоящий — перечитывает в порядке ids и пропускает исчезнувших.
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
