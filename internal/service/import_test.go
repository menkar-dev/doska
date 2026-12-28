package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

func importBoard(t *testing.T) (*store.Store, *Service, context.Context) {
	t.Helper()
	s, err := store.OpenMem(t, 7*24*time.Hour)
	store.Must(t, err)
	ctx := WithActor(context.Background(), Actor{Via: ViaUI})
	for _, who := range []string{"sample.person", "importer"} {
		_, err := s.EnsureAgent(ctx, who)
		store.Must(t, err)
	}
	// Человек с логином: упоминание его будит, и тишина импорта этим проверяется.
	svc := New(s)
	_, err = svc.Users().Create(ctx, UserInputDTO{Username: "watcher.one", Password: "watcher-password-1", Role: "member"})
	store.Must(t, err)
	return s, svc, ctx
}

func jiraFile(t *testing.T) []byte {
	b, err := os.ReadFile("testdata/jira.csv")
	store.Must(t, err)
	return b
}

func newTarget(key string) ImportOptionsDTO {
	return ImportOptionsDTO{Target: ImportTargetDTO{New: true, Key: key, Name: "Acme " + key}, KeepNumbers: true,
		CreateLabels: true, TimeZone: "Europe/Berlin", Statuses: map[string]string{"Shipped": "done"}}
}

func runImport(t *testing.T, svc *Service, ctx context.Context, data []byte, o ImportOptionsDTO) (*ImportPreviewDTO, *ImportResultDTO) {
	t.Helper()
	p, err := svc.Import().Preview(ctx, data, o)
	store.Must(t, err)
	o.Fingerprint = p.Fingerprint
	r, err := svc.Import().Run(ctx, data, o)
	store.Must(t, err)
	return p, r
}

type gotTask struct {
	id                                                   int64
	status, typ, assignee, title, desc, created, updated string
	done, due                                            string
	prio, points                                         int
}

func taskByKey(t *testing.T, s *store.Store, svc *Service, ctx context.Context, key string) gotTask {
	t.Helper()
	id, err := svc.Resolve(ctx, key)
	store.Must(t, err)
	var g gotTask
	g.id = id
	store.Must(t, s.DB.QueryRow(`SELECT st.key, t.type, t.assignee, t.title, t.description, CAST(t.created_at AS TEXT),
		CAST(t.updated_at AS TEXT), COALESCE(CAST(t.done_at AS TEXT), ''), COALESCE(CAST(t.due AS TEXT), ''), t.priority, COALESCE(t.points, 0)
		FROM tasks t JOIN workflow_statuses st ON st.id = t.status_id WHERE t.id = ?`, id).
		Scan(&g.status, &g.typ, &g.assignee, &g.title, &g.desc, &g.created, &g.updated, &g.done, &g.due, &g.prio, &g.points))
	return g
}

// stamp — время колонки без различий записи SQLite и Postgres.
func stamp(v string) string {
	for _, f := range []string{issue.TimeLayout, "2006-01-02 15:04:05.999999999-07"} {
		if d, err := time.Parse(f, v); err == nil {
			return d.UTC().Format(time.RFC3339)
		}
	}
	return v
}

func notesOf(n []ImportNoteDTO) map[string]int {
	m := map[string]int{}
	for _, x := range n {
		m[x.Kind] = x.Count
	}
	return m
}

func TestImportJira(t *testing.T) {
	s, svc, ctx := importBoard(t)
	data := jiraFile(t)
	sprintsBefore := count(t, s, "SELECT COUNT(*) FROM sprint_members")
	a, err := svc.Import().Analyze(ctx, data, newTarget("acme"))
	store.Must(t, err)
	if a.Source != "jira" || a.Issues != 6 || a.Delimiter != "," || a.Dates.Format != "dd/MMM/yy" || !a.KeepPossible || a.NewLabels != 2 {
		t.Fatalf("%+v", a)
	}
	for _, v := range a.Statuses {
		if v.Value == "Shipped" && v.Suggest != "done" {
			t.Errorf("Shipped с датой решения: %q", v.Suggest)
		}
		if v.Value == "In Progress" && v.Suggest != "in_progress" {
			t.Errorf("по названию: %q", v.Suggest)
		}
	}
	p, r := runImport(t, svc, ctx, data, newTarget("acme"))
	if p.Create != 5 || p.Fail != 1 || r.Imported != 5 || r.Failed != 1 {
		t.Fatalf("%+v %+v", p, r)
	}
	want := map[string]int{"empty_title": 1, "estimate_changed": 2, "person_unmatched": 1, "unknown_priority": 1,
		"closed_without_resolved": 1, "parent_missing": 1, "parent_of_subtask": 0}
	got := notesOf(r.Notes)
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: %d, нужно %d (%v)", k, got[k], n, got)
		}
	}

	story := taskByKey(t, s, svc, ctx, "ACME-2")
	if story.status != "in_progress" || story.typ != "story" || story.prio != 0 || story.points != 5 || story.assignee != "sample.person" ||
		story.due != "2026-02-28" && stamp(story.due) != "2026-02-28T00:00:00Z" {
		t.Errorf("story: %+v", story)
	}
	if stamp(story.created) != "2026-01-02T09:00:00Z" || stamp(story.updated) != "2026-01-20T10:30:00Z" || story.done != "" {
		t.Errorf("даты story: %+v", story)
	}
	bug := taskByKey(t, s, svc, ctx, "ACME-3")
	if bug.status != "done" || stamp(bug.done) != "2026-01-14T17:00:00Z" || bug.points != 8 || bug.prio != 3 || bug.assignee != "" {
		t.Errorf("bug: %+v", bug)
	}
	closed := taskByKey(t, s, svc, ctx, "ACME-7")
	if stamp(closed.done) != stamp(closed.updated) || closed.prio != 2 {
		t.Errorf("закрытая без даты: %+v", closed)
	}
	epic := taskByKey(t, s, svc, ctx, "ACME-1")
	if epic.typ != "epic" || epic.points != 0 || epic.assignee != "" {
		t.Errorf("epic: %+v", epic)
	}
	sub := taskByKey(t, s, svc, ctx, "ACME-4")
	for child, parent := range map[int64]int64{sub.id: story.id, story.id: epic.id, bug.id: epic.id} {
		if n := count(t, s, fmt.Sprintf("SELECT COUNT(*) FROM task_links WHERE kind = 'parent' AND src = %d AND dst = %d", parent, child)); n != 1 {
			t.Errorf("нет связи %d → %d", parent, child)
		}
	}
	if count(t, s, "SELECT COUNT(*) FROM task_links") != 3 {
		t.Error("лишние связи")
	}
	if n := count(t, s, "SELECT COUNT(*) FROM task_tags WHERE tag IN ('backend', 'ui')"); n != 3 {
		t.Errorf("метки: %d", n)
	}

	// Тишина: ни уведомлений, ни упоминаний, ни автора среди наблюдателей, ни спринтов.
	if n := count(t, s, "SELECT COUNT(*) FROM notifications"); n != 0 {
		t.Errorf("уведомлений %d", n)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM watchers WHERE who <> 'sample.person'"); n != 0 {
		t.Errorf("лишних наблюдателей %d", n)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM watchers WHERE who = 'sample.person'"); n != 2 {
		t.Errorf("исполнитель следит за %d", n)
	}
	if count(t, s, "SELECT COUNT(*) FROM sprint_members") != sprintsBefore || count(t, s, "SELECT COUNT(*) FROM tasks WHERE sprint IS NOT NULL OR next_sprint <> 0") != 0 {
		t.Error("спринты тронуты")
	}

	if n := count(t, s, "SELECT COUNT(*) FROM entries"); n != 5 {
		t.Errorf("записей журнала %d", n)
	}
	var text string
	store.Must(t, s.DB.QueryRow("SELECT text FROM entries WHERE task_id = ?", story.id).Scan(&text))
	if text != "Imported from Jira, original key ACME-2, reporter: Rita Reporter" {
		t.Error(text)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM audit WHERE subject = 'project:acme'"); n != 1 {
		t.Errorf("записей аудита %d", n)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM audit WHERE subject LIKE 'label:%'"); n != 0 {
		t.Errorf("аудит меток %d", n)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM task_keys"); n != 0 {
		t.Errorf("номера сохранены, прежних ключей не нужно: %d", n)
	}
	// Тот же текст своим комментарием будит: имя доске известно.
	_, err = s.Comment(ctx, sub.id, "importer", "@watcher.one please look")
	store.Must(t, err)
	if n := count(t, s, "SELECT COUNT(*) FROM notifications WHERE who = 'watcher.one'"); n != 1 {
		t.Errorf("контроль упоминания: %d", n)
	}
	// Следующая своя задача — после наибольшего номера.
	c, err := svc.Tasks().Create(ctx, TaskCreateDTO{Project: "acme", Title: "native"})
	store.Must(t, err)
	if id, _ := svc.Resolve(ctx, "ACME-8"); id != c.ID {
		t.Errorf("следующий номер: задача %d не ACME-8", c.ID)
	}
}

func TestImportRepeatAndDeleted(t *testing.T) {
	s, svc, ctx := importBoard(t)
	data := jiraFile(t)
	runImport(t, svc, ctx, data, newTarget("acme"))
	before := rows(t, s)

	again := newTarget("acme")
	again.Target = ImportTargetDTO{Key: "acme"}
	p, err := svc.Import().Preview(ctx, data, again)
	store.Must(t, err)
	if p.Create != 0 || p.Skip != 5 {
		t.Fatalf("%+v", p)
	}
	again.Fingerprint = p.Fingerprint
	if _, err := svc.Import().Run(ctx, data, again); err == nil || !errors.Is(err, i18n.ErrInvalid) {
		t.Fatal(err)
	}
	for tb, n := range rows(t, s) {
		if n != before[tb] {
			t.Errorf("повтор изменил %s", tb)
		}
	}

	// Удалённая создаётся заново, остальные пропускаются; свободный номер возвращается к ней.
	bug := taskByKey(t, s, svc, ctx, "ACME-3")
	_, err = s.DB.Exec("DELETE FROM tasks WHERE id = ?", bug.id)
	store.Must(t, err)
	p, r := runImport(t, svc, ctx, data, again)
	if r.Imported != 1 || r.Skipped != 4 || p.First[0].Key != "ACME-3" {
		t.Fatalf("%+v %+v", p, r)
	}
}

func TestImportNativeNumberIsNotImported(t *testing.T) {
	_, svc, ctx := importBoard(t)
	name, prefix := "Own", "ACME"
	_, err := svc.Projects().Create(ctx, ProjectInputDTO{Key: "own", Name: &name, Prefix: &prefix})
	store.Must(t, err)
	_, err = svc.Tasks().Create(ctx, TaskCreateDTO{Project: "own", Title: "native ACME-1"})
	store.Must(t, err)
	o := newTarget("own")
	o.Target = ImportTargetDTO{Key: "own"}
	p, r := runImport(t, svc, ctx, jiraFile(t), o)
	if r.Imported != 5 || r.Skipped != 0 || p.First[0].Key != "ACME-2" {
		t.Fatalf("%+v %+v", p, r)
	}
}

func TestImportOriginalKeyElsewhere(t *testing.T) {
	s, svc, ctx := importBoard(t)
	o := newTarget("moved")
	o.Target.Prefix = "NEW"
	_, r := runImport(t, svc, ctx, jiraFile(t), o)
	if r.Imported != 5 {
		t.Fatal(r.Imported)
	}
	// Исходный ключ находит задачу и занимает префикс.
	id, err := svc.Resolve(ctx, "ACME-2")
	store.Must(t, err)
	if other, _ := svc.Resolve(ctx, "NEW-2"); other != id {
		t.Error("ACME-2 и NEW-2 — разные задачи", id, other)
	}
	name, prefix := "Late", "ACME"
	if _, err := svc.Projects().Create(ctx, ProjectInputDTO{Key: "late", Name: &name, Prefix: &prefix}); err == nil {
		t.Error("префикс ACME должен быть занят")
	}
	// Префикс уже чужой — ключи только показываются, предпросмотр об этом говорит.
	o = newTarget("second")
	p, _ := runImport(t, svc, ctx, jiraFile(t), o)
	if len(p.Hints) < 2 || !strings.Contains(strings.Join(p.Hints, "\n"), "prefix ACME") {
		t.Error(p.Hints)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM task_keys WHERE key LIKE 'ACME-%'"); n != 5 {
		t.Error(n)
	}
}

func TestImportBoardChanged(t *testing.T) {
	s, svc, ctx := importBoard(t)
	data := jiraFile(t)
	name := "Own"
	_, err := svc.Projects().Create(ctx, ProjectInputDTO{Key: "own", Name: &name})
	store.Must(t, err)
	o := newTarget("own")
	o.Target = ImportTargetDTO{Key: "own"}
	p, err := svc.Import().Preview(ctx, data, o)
	store.Must(t, err)
	_, err = svc.Tasks().Create(ctx, TaskCreateDTO{Project: "own", Title: "in between"})
	store.Must(t, err)
	o.Fingerprint = p.Fingerprint
	before := rows(t, s)
	if _, err := svc.Import().Run(ctx, data, o); !errors.Is(err, i18n.ErrConflict) {
		t.Fatal(err)
	}
	for tb, n := range rows(t, s) {
		if n != before[tb] {
			t.Errorf("отказ изменил %s", tb)
		}
	}
	// Проект с тем же ключом появился после предпросмотра нового.
	o = newTarget("taken")
	p, err = svc.Import().Preview(ctx, data, o)
	store.Must(t, err)
	_, err = svc.Projects().Create(ctx, ProjectInputDTO{Key: "taken", Name: &name})
	store.Must(t, err)
	o.Fingerprint = p.Fingerprint
	if _, err := svc.Import().Run(ctx, data, o); !errors.Is(err, i18n.ErrConflict) {
		t.Fatal(err)
	}
}

// failingUnits роняет запись с номером at уже после того, как та выполнилась.
type failingUnits struct {
	issue.AdminRepo
	at, n *int
}

var errBoom = errors.New("boom")

func (f failingUnits) step(err error) error {
	if *f.n++; err == nil && *f.n == *f.at {
		return errBoom
	}
	return err
}

func (f failingUnits) Write(ctx context.Context, fn func(issue.AdminTx) error) error {
	return f.AdminRepo.Write(ctx, func(tx issue.AdminTx) error { return fn(failingTx{tx, f}) })
}

type failingTx struct {
	issue.AdminTx
	f failingUnits
}

func (t failingTx) Audit(ctx context.Context, a, b string, m i18n.M) error {
	return t.f.step(t.AdminTx.Audit(ctx, a, b, m))
}
func (t failingTx) ImportTx() issue.ImportTx { return failingImport{t.AdminTx.ImportTx(), t.f} }
func (t failingTx) LabelTx() issue.LabelTx   { return failingLabels{t.AdminTx.LabelTx(), t.f} }
func (t failingTx) VersionTx() issue.VersionTx {
	return failingVersions{t.AdminTx.VersionTx(), t.f}
}

type failingVersions struct {
	issue.VersionTx
	f failingUnits
}

func (t failingVersions) InsertVersion(ctx context.Context, p, n, d, a, b string) (int64, error) {
	id, err := t.VersionTx.InsertVersion(ctx, p, n, d, a, b)
	return id, t.f.step(err)
}

type failingLabels struct {
	issue.LabelTx
	f failingUnits
}

func (t failingLabels) InsertQuickLabel(ctx context.Context, l string) error {
	return t.f.step(t.LabelTx.InsertQuickLabel(ctx, l))
}

type failingImport struct {
	issue.ImportTx
	f failingUnits
}

func (t failingImport) InsertImported(ctx context.Context, r []issue.ImportRow) ([]int64, error) {
	ids, err := t.ImportTx.InsertImported(ctx, r)
	return ids, t.f.step(err)
}
func (t failingImport) AddImportedTags(ctx context.Context, v []issue.ImportTag) error {
	return t.f.step(t.ImportTx.AddImportedTags(ctx, v))
}
func (t failingImport) AppendImported(ctx context.Context, a string, v []issue.ImportEvent) error {
	return t.f.step(t.ImportTx.AppendImported(ctx, a, v))
}
func (t failingImport) AppendImportedQuiet(ctx context.Context, a string, v []issue.ImportEvent) error {
	return t.f.step(t.ImportTx.AppendImportedQuiet(ctx, a, v))
}
func (t failingImport) AppendImportedComments(ctx context.Context, a string, v []issue.ImportEntry) error {
	return t.f.step(t.ImportTx.AppendImportedComments(ctx, a, v))
}
func (t failingImport) RemoveImportWatchers(ctx context.Context, v []int64) error {
	return t.f.step(t.ImportTx.RemoveImportWatchers(ctx, v))
}
func (t failingImport) SetImportedAssignee(ctx context.Context, who string, v []int64) error {
	return t.f.step(t.ImportTx.SetImportedAssignee(ctx, who, v))
}
func (t failingImport) RecordImports(ctx context.Context, v []issue.ImportRecord) error {
	return t.f.step(t.ImportTx.RecordImports(ctx, v))
}
func (t failingImport) RememberKeys(ctx context.Context, v []issue.KeyAlias) error {
	return t.f.step(t.ImportTx.RememberKeys(ctx, v))
}
func (t failingImport) InsertImportedLinks(ctx context.Context, v []issue.ImportLink) error {
	return t.f.step(t.ImportTx.InsertImportedLinks(ctx, v))
}
func (t failingImport) SetNextNumber(ctx context.Context, p string, n int64) error {
	return t.f.step(t.ImportTx.SetNextNumber(ctx, p, n))
}

var importTables = []string{"projects", "project_members", "tasks", "task_tags", "task_keys", "task_links", "task_imports",
	"labels", "versions", "entries", "watchers", "notifications", "audit"}

func importState(t *testing.T, s *store.Store) string {
	t.Helper()
	var b strings.Builder
	for _, tb := range importTables {
		fmt.Fprintf(&b, "%s=%d ", tb, count(t, s, "SELECT COUNT(*) FROM "+tb))
	}
	return b.String()
}

func TestImportAllOrNothing(t *testing.T) {
	for name, c := range map[string]struct {
		data  []byte
		steps int
	}{"jira": {jiraFile(t), 13}, "content": {content(), 11}} {
		t.Run(name, func(t *testing.T) {
			s, svc, ctx := importBoard(t)
			o := newTarget("acme")
			o.Target.Prefix = "NEW"
			p, err := svc.Import().Preview(ctx, c.data, o)
			store.Must(t, err)
			o.Fingerprint = p.Fingerprint
			before := importState(t, s)
			for at := 1; ; at++ {
				n := 0
				broken := NewImportService(s.ImportReads(), failingUnits{s.AdminRepo(), &at, &n})
				_, err := broken.Run(ctx, c.data, o)
				if err == nil {
					// Сбоить больше нечему: все виды записей пройдены.
					if at < c.steps {
						t.Errorf("шагов записи всего %d", at-1)
					}
					return
				}
				if !errors.Is(err, errBoom) {
					t.Fatal(err)
				}
				if after := importState(t, s); after != before {
					t.Fatalf("сбой на шаге %d оставил следы:\n%s\n%s", at, before, after)
				}
			}
		})
	}
}

// changingUnits правит доску между планом вне блокировки и записью.
type changingUnits struct {
	issue.AdminRepo
	change func()
}

func (c changingUnits) Write(ctx context.Context, fn func(issue.AdminTx) error) error {
	c.change()
	return c.AdminRepo.Write(ctx, fn)
}

func TestImportBoardChangedBeforeWrite(t *testing.T) {
	s, svc, ctx := importBoard(t)
	name := "Own"
	_, err := svc.Projects().Create(ctx, ProjectInputDTO{Key: "own", Name: &name})
	store.Must(t, err)
	o := newTarget("own")
	o.Target = ImportTargetDTO{Key: "own"}
	data := jiraFile(t)
	p, err := svc.Import().Preview(ctx, data, o)
	store.Must(t, err)
	o.Fingerprint = p.Fingerprint
	late := NewImportService(s.ImportReads(), changingUnits{s.AdminRepo(), func() {
		_, err := svc.Tasks().Create(ctx, TaskCreateDTO{Project: "own", Title: "in between"})
		store.Must(t, err)
	}})
	if _, err := late.Run(ctx, data, o); !errors.Is(err, i18n.ErrConflict) {
		t.Fatal(err)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM task_imports"); n != 0 {
		t.Error(n)
	}
}

func intoExisting(key string) ImportOptionsDTO {
	o := newTarget(key)
	o.Target = ImportTargetDTO{Key: key}
	return o
}

func TestImportLaterFileKeepsNumbers(t *testing.T) {
	s, svc, ctx := importBoard(t)
	runImport(t, svc, ctx, []byte("Summary,Issue key,Issue Type\none,KK-1,Task\ntwo,KK-2,Task\n"), newTarget("kk"))
	native, err := svc.Tasks().Create(ctx, TaskCreateDTO{Project: "kk", Title: "native KK-3"})
	store.Must(t, err)
	// Выгрузка «новые сверху»: свободные номера остаются своими, занятый KK-3 — следующий после всех.
	data := []byte("Summary,Issue key,Issue Type\nn150,KK-150,Task\nn101,KK-101,Task\nn3,KK-3,Task\n")
	p, r := runImport(t, svc, ctx, data, intoExisting("kk"))
	if r.Imported != 3 || notesOf(r.Notes)["number_taken"] != 1 {
		t.Fatalf("%+v", r)
	}
	for _, n := range r.Notes {
		if n.Kind == "number_taken" && (n.Rows[0].Key != "KK-3" || n.Rows[0].Detail != "KK-151") {
			t.Errorf("%+v", n.Rows)
		}
	}
	keys := []string{p.First[0].Key, p.First[1].Key, p.First[2].Key}
	if strings.Join(keys, " ") != "KK-150 KK-101 KK-151" {
		t.Error(keys)
	}
	if id, _ := svc.Resolve(ctx, "KK-3"); id != native.ID {
		t.Error("KK-3 увели у своей задачи")
	}
	c, err := svc.Tasks().Create(ctx, TaskCreateDTO{Project: "kk", Title: "after"})
	store.Must(t, err)
	if id, _ := svc.Resolve(ctx, "KK-152"); id != c.ID {
		t.Error("следующий номер не KK-152")
	}
	// Тот же ключ под другими заголовками (уже не Jira) — та же задача.
	p, err = svc.Import().Preview(ctx, []byte("title,key\nn101,KK-101\n"), intoExisting("kk"))
	store.Must(t, err)
	if p.Skip != 1 || p.Create != 0 || count(t, s, "SELECT COUNT(*) FROM task_imports WHERE source = 'jira'") == 0 {
		t.Fatalf("%+v", p)
	}
}

func TestImportMovedIssue(t *testing.T) {
	s, svc, ctx := importBoard(t)
	data := []byte("Summary,Issue key,Issue Type\nparent,MM-1,Epic\n")
	runImport(t, svc, ctx, data, newTarget("mm"))
	name, other := "Other", "other"
	_, err := svc.Projects().Create(ctx, ProjectInputDTO{Key: other, Name: &name})
	store.Must(t, err)
	id, _ := svc.Resolve(ctx, "MM-1")
	_, err = svc.Tasks().Update(ctx, id, TaskPatchDTO{Project: &other}, false)
	store.Must(t, err)

	// Повтор в прежний проект: не дубль, и переехавшая не становится родителем через проект.
	_, r := runImport(t, svc, ctx, []byte("Summary,Issue key,Issue Type,Parent\nparent,MM-1,Epic,\nchild,MM-2,Task,MM-1\n"), intoExisting("mm"))
	if r.Imported != 1 || r.Skipped != 1 || notesOf(r.Notes)["parent_missing"] != 1 {
		t.Fatalf("%+v", r)
	}
	// Импорт туда, куда задача переехала, её тоже не повторяет.
	p, err := svc.Import().Preview(ctx, data, intoExisting(other))
	store.Must(t, err)
	if p.Skip != 1 || p.Create != 0 || count(t, s, "SELECT COUNT(*) FROM task_links") != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestImportDatesAndSelfParent(t *testing.T) {
	s, svc, ctx := importBoard(t)
	data := []byte("Summary,Issue key,Status,Created,Updated,Resolved,Parent\n" +
		"future,DD-1,Done,2099-01-01,2099-01-02,2099-01-03,DD-1\n" +
		"early,DD-2,Done,2026-03-10,2026-03-11,2026-03-01,\n" +
		"no created,DD-3,Done,,2026-03-11,2026-03-05,\n")
	p, r := runImport(t, svc, ctx, data, newTarget("dd"))
	got := notesOf(r.Notes)
	if got["date_future"] != 1 || got["resolved_before_created"] != 1 || got["parent_cycle"] != 1 {
		t.Fatal(got, p)
	}
	now := time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	for _, key := range []string{"DD-1", "DD-2", "DD-3"} {
		g := taskByKey(t, s, svc, ctx, key)
		if stamp(g.created) > now || stamp(g.done) > now || stamp(g.done) < stamp(g.created) {
			t.Errorf("%s: %+v", key, g)
		}
	}
	if g := taskByKey(t, s, svc, ctx, "DD-2"); stamp(g.done) != "2026-03-09T23:00:00Z" {
		t.Error(g.done)
	}
	if g := taskByKey(t, s, svc, ctx, "DD-3"); stamp(g.created) != "2026-03-04T23:00:00Z" {
		t.Error(g.created)
	}
}

func TestImportDisabledUser(t *testing.T) {
	s, svc, ctx := importBoard(t)
	var id int64
	store.Must(t, s.DB.QueryRow("SELECT id FROM users WHERE author = 'sample.person'").Scan(&id))
	off := true
	_, err := svc.Users().Update(ctx, id, UserPatchDTO{Disabled: &off})
	store.Must(t, err)
	data := jiraFile(t)
	a, err := svc.Import().Analyze(ctx, data, newTarget("acme"))
	store.Must(t, err)
	for _, v := range a.People {
		if v.Suggest == "sample.person" {
			t.Error("предложен отключённый")
		}
	}
	o := newTarget("acme")
	o.People = map[string]string{"sample.person": "sample.person"}
	if _, err := svc.Import().Preview(ctx, data, o); !errors.Is(err, i18n.ErrInvalid) {
		t.Error("отключённого приняли:", err)
	}
}

func TestImportLabelCaps(t *testing.T) {
	s, svc, ctx := importBoard(t)
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write([]string{"Summary", "Labels"})
	var huge []string
	for i := 0; i < 100_000; i++ {
		huge = append(huge, fmt.Sprintf("a%d", i))
	}
	w.Write([]string{"huge", strings.Join(huge, ",")})
	for r := 0; r < 11; r++ {
		var row []string
		for i := 0; i < 50; i++ {
			row = append(row, fmt.Sprintf("r%d-%d", r, i))
		}
		w.Write([]string{"row", strings.Join(row, ",")})
	}
	w.Flush()
	_, r := runImport(t, svc, ctx, b.Bytes(), newTarget("l"))
	got := notesOf(r.Notes)
	if got["labels_per_issue"] != 1 || got["labels_per_file"] != 2 {
		t.Fatal(got)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM labels"); n != 500 {
		t.Error("меток", n)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM task_tags"); n != 500 {
		t.Error("на задачах", n)
	}
}

func TestImportAccess(t *testing.T) {
	_, svc, _ := importBoard(t)
	data := jiraFile(t)
	admin := &issue.Principal{Name: "root", Author: "root", Admin: true}
	member := &issue.Principal{Name: "bob", Author: "bob"}
	bg := context.Background()
	allowed := map[string]context.Context{
		"без токена":          WithActor(bg, Actor{Via: ViaUI}),
		"администратор в UI":  issue.WithPrincipal(WithActor(bg, Actor{Via: ViaUI}), admin),
		"личный токен админа": issue.WithPrincipal(WithActor(bg, Actor{Via: ViaREST}), admin),
	}
	refused := map[string]context.Context{
		"внутренний вызов":     bg,
		"общий токен":          WithActor(bg, Actor{Via: ViaREST}),
		"MCP общий":            WithActor(bg, Actor{Via: ViaMCP}),
		"MCP админ":            issue.WithPrincipal(WithActor(bg, Actor{Via: ViaMCP}), admin),
		"участник":             issue.WithPrincipal(WithActor(bg, Actor{Via: ViaUI}), member),
		"агент личным токеном": WithWriter(WithActor(bg, Actor{Via: ViaREST}), admin),
		"агент не админ":       WithWriter(WithActor(bg, Actor{Via: ViaREST}), member),
	}
	o := newTarget("acme")
	for name, ctx := range allowed {
		if _, err := svc.Import().Analyze(ctx, data, o); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, ctx := range refused {
		_, e1 := svc.Import().Analyze(ctx, data, o)
		_, e2 := svc.Import().Preview(ctx, data, o)
		_, e3 := svc.Import().Run(ctx, data, o)
		for _, err := range []error{e1, e2, e3} {
			if !errors.Is(err, i18n.ErrForbidden) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

func TestImportRefusals(t *testing.T) {
	_, svc, ctx := importBoard(t)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	for name, c := range map[string]struct {
		data string
		o    ImportOptionsDTO
		want string
	}{
		"без названия":       {"Alpha,Beta\nSecret Person,2\n", newTarget("a"), "title"},
		"неоднозначная дата": {"Summary,Created\nSecret Person,03/04/26\n", newTarget("a"), "date format"},
		"статус":             {"Summary,Status\nSecret Person,Limbo\n", newTarget("a"), `"Limbo"`},
		"ключ проекта":       {"Summary\nSecret Person\n", newTarget("Плохой ключ"), "project key"},
	} {
		_, err := svc.Import().Preview(ctx, []byte(c.data), c.o)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	p, _ := runImport(t, svc, ctx, []byte("Summary,Assignee\nSecret Task,Secret Person\n"), newTarget("plain"))
	if len(p.Hints) == 0 || !strings.Contains(p.Hints[0], "duplicates") {
		t.Error("нет предупреждения о дублях", p.Hints)
	}
	if strings.Contains(logs.String(), "Secret") {
		t.Errorf("содержимое файла в логе: %s", logs.String())
	}
}

func TestImportLongTextAndLabels(t *testing.T) {
	s, svc, ctx := importBoard(t)
	long := strings.Repeat("я", issue.MaxTitle+10)
	big := strings.Repeat("ж", issue.MaxText)
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write([]string{"Summary", "Description", "Labels"})
	w.Write([]string{long, "tail", strings.Repeat("l", 61)})
	w.Write([]string{"=HYPERLINK(\"x\")", big, "fresh"})
	w.Flush()
	o := newTarget("long")
	o.CreateLabels = false
	p, r := runImport(t, svc, ctx, b.Bytes(), o)
	got := notesOf(r.Notes)
	if got["title_cut"] != 1 || got["description_cut"] != 1 || got["label_too_long"] != 1 || got["label_not_created"] != 1 {
		t.Fatal(got)
	}
	g := taskByKey(t, s, svc, ctx, p.First[0].Key)
	if len([]rune(g.title)) != issue.MaxTitle || !strings.HasPrefix(g.desc, long+"\n\ntail") {
		t.Error("название не поднято в описание")
	}
	if g2 := taskByKey(t, s, svc, ctx, p.First[1].Key); len(g2.desc) > issue.MaxText || len(g2.desc) < issue.MaxText-4 {
		t.Error(len(g2.desc))
	}
	if count(t, s, "SELECT COUNT(*) FROM labels") != 0 || count(t, s, "SELECT COUNT(*) FROM task_tags") != 0 {
		t.Error("метки без разрешения")
	}
}

func TestImportListEscapesFormulas(t *testing.T) {
	_, svc, ctx := importBoard(t)
	data := "Summary,Issue key,Priority\nx,=1+2,@cmd\n"
	p, err := svc.Import().Preview(ctx, []byte(data), newTarget("f"))
	store.Must(t, err)
	recs, err := csv.NewReader(strings.NewReader(p.List)).ReadAll()
	store.Must(t, err)
	if len(recs) != 2 || recs[1][1] != "'=1+2" || recs[1][3] != "'@CMD" && recs[1][3] != "'@cmd" {
		t.Fatalf("%q", recs)
	}
}

func TestImportHierarchyRules(t *testing.T) {
	s, svc, ctx := importBoard(t)
	data := "Summary,Issue key,Issue Type,Parent\n" +
		"initiative,H-1,Initiative,\n" +
		"epic under initiative,H-2,Epic,H-1\n" +
		"subtask under epic,H-3,Sub-task,H-2\n" +
		"task,H-4,Task,H-2\n" +
		"subtask,H-5,Sub-task,H-4\n" +
		"child of subtask,H-6,Task,H-5\n" +
		"loop a,H-7,Story,H-8\n" +
		"loop b,H-8,Story,H-7\n"
	_, r := runImport(t, svc, ctx, []byte(data), newTarget("h"))
	got := notesOf(r.Notes)
	if got["parent_of_epic"] != 1 || got["parent_subtask_epic"] != 1 || got["parent_is_subtask"] != 1 || got["parent_cycle"] != 1 {
		t.Fatal(got)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM task_links WHERE kind = 'parent'"); n != 3 {
		t.Error(n)
	}
	// Родитель, импортированный раньше в тот же проект.
	o := newTarget("h")
	o.Target = ImportTargetDTO{Key: "h"}
	_, r = runImport(t, svc, ctx, []byte("Summary,Issue key,Issue Type,Parent\nlate child,H-9,Task,H-2\n"), o)
	if r.Imported != 1 || len(r.Notes) != 0 || count(t, s, "SELECT COUNT(*) FROM task_links WHERE kind = 'parent'") != 4 {
		t.Error(r.Notes)
	}
}

// Десять тысяч задач — меньше двадцати секунд и на SQLite, и на Postgres.
func TestImportSpeed(t *testing.T) {
	if testing.Short() {
		t.Skip("долгий")
	}
	s, svc, ctx := importBoard(t)
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write([]string{"Summary", "Issue key", "Issue id", "Parent id", "Issue Type", "Status", "Assignee", "Created", "Updated", "Labels", "Description"})
	for i := 1; i <= 10000; i++ {
		parent, typ := "", "Epic"
		if i%20 != 1 {
			parent, typ = fmt.Sprint(100000+(i-1)/20*20+1), "Story"
		}
		w.Write([]string{fmt.Sprintf("Task %d", i), fmt.Sprintf("SPD-%d", i), fmt.Sprint(100000 + i), parent, typ, "To Do", "sample.person",
			"02/Jan/26 10:00", "03/Jan/26 10:00", fmt.Sprintf("l%d", i%14), strings.Repeat("description text ", 30)})
	}
	w.Flush()
	start := time.Now()
	p, err := svc.Import().Preview(ctx, b.Bytes(), newTarget("spd"))
	store.Must(t, err)
	planned := time.Since(start)
	o := newTarget("spd")
	o.Fingerprint = p.Fingerprint
	start = time.Now()
	r, err := svc.Import().Run(ctx, b.Bytes(), o)
	store.Must(t, err)
	took := time.Since(start)
	t.Logf("10000 задач: предпросмотр %v, импорт %v", planned, took)
	if r.Imported != 10000 || took > 20*time.Second {
		t.Fatal(r.Imported, took)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM tasks WHERE LENGTH(rank) > 16"); n != 0 {
		t.Error("длинные ранги", n)
	}
}
