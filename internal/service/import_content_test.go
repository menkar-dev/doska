package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

var contentHead = []string{"Summary", "Issue key", "Status", "Issue Type", "Created", "Updated", "Description", "Comment", "Comment", "Comment",
	"Outward issue link (Blocks)", "Outward issue link (Blocks)", "Inward issue link (Blocks)", "Outward issue link (Duplicate)",
	"Outward issue link (Relates)", "Outward issue link (Cloners)", "Fix Version/s", "Fix Version/s", "Sprint", "Attachment"}

type contentRow struct {
	title, key, desc                                string
	comments                                        []string
	blocks1, blocks2, blockedBy, dup, relates, clon string
	v1, v2, sprint, file                            string
}

func contentFile(rows ...contentRow) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write(contentHead)
	for _, r := range rows {
		c := append(r.comments, "", "", "")
		w.Write([]string{r.title, r.key, "To Do", "Task", "01/Jan/26 09:00", "02/Jan/26 09:00", r.desc, c[0], c[1], c[2],
			r.blocks1, r.blocks2, r.blockedBy, r.dup, r.relates, r.clon, r.v1, r.v2, r.sprint, r.file})
	}
	w.Flush()
	return b.Bytes()
}

func content() []byte {
	return contentFile(
		contentRow{title: "One", key: "ACME-1", desc: "h2. Head\n#1 and @watcher.one\n{code}\n#1 *x*\n{code}",
			comments: []string{"05/Jan/26 10:00;ann;second *bold*; with #1 and @watcher.one", "03/Jan/26 10:00;ann;first", "05/Jan/26 10:00;bob;third"},
			blocks1:  "ACME-2", v1: "1.0", v2: "2.0", sprint: "Sprint 3", file: "03/Jan/26 10:00;ann;a.png;https://example.org/a.png"},
		contentRow{title: "Two", key: "ACME-2", comments: []string{"not the form; kept whole", "01/Jan/37 10:00;ann;from the future"},
			blocks1: "ACME-3", blockedBy: "ACME-1", relates: "ACME-1", v1: "1.0"},
		contentRow{title: "Three", key: "ACME-3", blocks1: "ACME-1", dup: "ACME-4", v1: "2.0"},
		contentRow{title: "Four", key: "ACME-4", comments: []string{"04/Jan/26 10:00;;no author", "04/Jan/26 10:00;ann;" + strings.Repeat("я", 40000)},
			dup: "ACME-3", relates: "ACME-9", clon: "ACME-1", v1: "x", v2: "7"},
	)
}

func links(t *testing.T, s *store.Store, svc *Service, kind string) []string {
	t.Helper()
	rows, err := s.DB.Query(`SELECT l.src, l.dst FROM task_links l WHERE l.kind = ? ORDER BY l.id`, kind)
	store.Must(t, err)
	defer rows.Close()
	var out []string
	name := map[int64]string{}
	var pairs [][2]int64
	for rows.Next() {
		var a, b int64
		store.Must(t, rows.Scan(&a, &b))
		pairs = append(pairs, [2]int64{a, b})
	}
	rows.Close()
	for _, p := range pairs {
		for _, id := range p {
			var seq int
			store.Must(t, s.DB.QueryRow(`SELECT seq FROM tasks WHERE id = ?`, id).Scan(&seq))
			name[id] = fmt.Sprint(seq)
		}
		out = append(out, name[p[0]]+">"+name[p[1]])
	}
	return out
}

func comments(t *testing.T, s *store.Store, id int64) []string {
	t.Helper()
	rows, err := s.DB.Query(`SELECT author, text, CAST(at AS TEXT) FROM entries WHERE task_id = ? AND kind = 'comment' ORDER BY id`, id)
	store.Must(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a, text, at string
		store.Must(t, rows.Scan(&a, &text, &at))
		out = append(out, stamp(at)+" "+a+"|"+text)
	}
	return out
}

func TestImportContent(t *testing.T) {
	s, svc, ctx := importBoard(t)
	o := newTarget("acme")
	p, r := runImport(t, svc, ctx, content(), o)
	if p.Create != 4 || r.Comments != 7 || p.Comments != 7 || r.Attachments != 1 || r.Versions != 2 || r.NewVersions != 2 {
		t.Fatalf("%+v %+v", p.ImportCountsDTO, r.ImportCountsDTO)
	}
	got := notesOf(r.Notes)
	for k, n := range map[string]int{issue.ImpCommentWhole: 1, issue.ImpCommentCut: 1, issue.ImpDateFuture: 1, issue.ImpLinkCycle: 1,
		issue.ImpLinkMutual: 1, issue.ImpLinkMissing: 1, issue.ImpVersionExtra: 2, issue.ImpVersionBad: 1, issue.ImpAttachment: 1} {
		if got[k] != n {
			t.Errorf("%s: %d, нужно %d (%v)", k, got[k], n, got)
		}
	}
	if len(p.Hints) == 0 || !strings.Contains(strings.Join(p.Hints, " "), "Sprints are not carried over") {
		t.Errorf("спринты: %v", p.Hints)
	}
	if count(t, s, "SELECT COUNT(*) FROM task_tags") != 0 {
		t.Error("спринт без выбора не метка")
	}
	// ACME-1 → 2 названо с обеих сторон — одна связь; 3 → 1 замыкает цикл.
	if g := strings.Join(links(t, s, svc, "blocks"), " "); g != "1>2 2>3" {
		t.Errorf("blocks: %s", g)
	}
	if g := strings.Join(links(t, s, svc, "duplicates"), " "); g != "3>4" {
		t.Errorf("duplicates: %s", g)
	}
	// Связь «relates» и прочий тип (Cloners) — «relates to», хранится от меньшего номера.
	if g := strings.Join(links(t, s, svc, "relates_to"), " "); g != "1>2 1>4" {
		t.Errorf("relates: %s", g)
	}

	one := taskByKey(t, s, svc, ctx, "ACME-1")
	list := comments(t, s, one.id)
	want := []string{"2026-01-03T09:00:00Z importer|[Jira] ann · 2026-01-03 10:00\nfirst",
		"2026-01-05T09:00:00Z importer|[Jira] ann · 2026-01-05 10:00\nsecond **bold**; with #\u20601 and @\u2060watcher.one",
		"2026-01-05T09:00:00Z importer|[Jira] bob · 2026-01-05 10:00\nthird"}
	if len(list) != 3 {
		t.Fatalf("%q", list)
	}
	for i := range list {
		_, text, _ := strings.Cut(list[i], "|")
		_, wt, _ := strings.Cut(want[i], "|")
		if text != wt || !strings.HasPrefix(list[i], want[i][:len("2026-01-03T09:00:00Z")]) {
			t.Errorf("комментарий %d: %q, нужно %q", i, list[i], want[i])
		}
	}
	if one.desc != "## Head\n#\u20601 and @\u2060watcher.one\n```\n#1 *x*\n```" {
		t.Errorf("описание: %q", one.desc)
	}
	two := comments(t, s, taskByKey(t, s, svc, ctx, "ACME-2").id)
	if len(two) != 2 || !strings.HasSuffix(two[0], "|[Jira] ann · 2037-01-01 10:00\nfrom the future") || !strings.HasSuffix(two[1], "|[Jira]\nnot the form; kept whole") {
		t.Errorf("%q", two)
	}
	if at, _, _ := strings.Cut(two[0], " "); at > time.Now().UTC().Format(time.RFC3339) {
		t.Errorf("будущее: %s", at)
	}
	four := comments(t, s, taskByKey(t, s, svc, ctx, "ACME-4").id)
	if len(four) != 2 || !strings.Contains(four[0], "|[Jira] · 2026-01-04 10:00\nno author") {
		t.Errorf("%q", four[0])
	}
	if n := len(four[1]); n > issue.MaxText+100 || n < issue.MaxText/2 {
		t.Errorf("обрезано до %d", n)
	}

	// Тишина: ни уведомлений, ни наблюдателей.
	if n := count(t, s, "SELECT COUNT(*) FROM notifications"); n != 0 {
		t.Errorf("уведомлений %d", n)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM watchers"); n != 0 {
		t.Errorf("наблюдателей %d", n)
	}

	versions := map[string]int{}
	for _, v := range []string{"1.0", "2.0"} {
		versions[v] = count(t, s, "SELECT COUNT(*) FROM tasks t JOIN versions v ON v.id = t.fix_version WHERE v.name = '"+v+"' AND v.status = 'unreleased'")
	}
	if versions["1.0"] != 1 || versions["2.0"] != 2 || count(t, s, "SELECT COUNT(*) FROM versions") != 2 {
		t.Errorf("версии: %v", versions)
	}

	// Повтор: ничего не добавляется; новая задача связывается с прежней, у прежней новых комментариев нет.
	before := importState(t, s)
	later := contentFile(
		contentRow{title: "One", key: "ACME-1", comments: []string{"07/Jan/26 10:00;ann;late"}, blocks1: "ACME-5"},
		contentRow{title: "Five", key: "ACME-5", comments: []string{"07/Jan/26 10:00;ann;new"}, blocks1: "ACME-1", relates: "ACME-2", v1: "2.0"},
	)
	_, r = runImport(t, svc, ctx, later, intoExisting("acme"))
	if r.Imported != 1 || r.Comments != 1 || r.Links != 2 || r.NewVersions != 0 {
		t.Fatalf("%+v %v (было %s)", r, notesOf(r.Notes), before)
	}
	if notesOf(r.Notes)[issue.ImpLinkCycle] != 1 {
		t.Errorf("цикл через прежнюю связь: %v", notesOf(r.Notes))
	}
	if len(comments(t, s, one.id)) != 3 || count(t, s, "SELECT COUNT(*) FROM versions") != 2 {
		t.Error("пропущенная задача изменилась")
	}
	if g := strings.Join(links(t, s, svc, "blocks"), " "); g != "1>2 2>3 1>5" {
		t.Errorf("blocks после повтора: %s", g)
	}
	state := importState(t, s)
	if _, err := svc.Import().Run(ctx, later, intoExisting("acme")); err == nil {
		t.Error("без отпечатка предпросмотра не пишет")
	}
	p, err := svc.Import().Preview(ctx, later, intoExisting("acme"))
	store.Must(t, err)
	if p.Create != 0 || p.Links != 0 || p.Comments != 0 || importState(t, s) != state {
		t.Errorf("повтор: %+v", p)
	}
}

func TestImportVersionsExisting(t *testing.T) {
	s, svc, ctx := importBoard(t)
	name := "Vers"
	_, err := svc.Projects().Create(ctx, ProjectInputDTO{Key: "vers", Name: &name})
	store.Must(t, err)
	rel := "2.0"
	old := "1.0"
	v, err := svc.Versions().Create(ctx, "vers", VersionInputDTO{Name: &rel})
	store.Must(t, err)
	_, err = svc.Versions().Create(ctx, "vers", VersionInputDTO{Name: &old})
	store.Must(t, err)
	_, err = svc.Versions().Release(ctx, v.ID, ReleaseInputDTO{})
	store.Must(t, err)
	data := contentFile(
		contentRow{title: "a", key: "VV-1", v1: "2.0"},
		contentRow{title: "b", key: "VV-2", v1: "1.0"},
		contentRow{title: "c", key: "VV-3", v1: "3.0"},
	)
	_, r := runImport(t, svc, ctx, data, intoExisting("vers"))
	if r.Versions != 2 || r.NewVersions != 1 || notesOf(r.Notes)[issue.ImpVersionDone] != 1 {
		t.Fatalf("%+v %v", r.ImportCountsDTO, notesOf(r.Notes))
	}
	if n := count(t, s, "SELECT COUNT(*) FROM tasks WHERE fix_version IS NOT NULL"); n != 2 {
		t.Errorf("с версией %d", n)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM versions WHERE status = 'released'"); n != 1 || count(t, s, "SELECT COUNT(*) FROM versions") != 3 {
		t.Errorf("выпущенную не трогать: %d", n)
	}
}

func TestImportSprintLabelAndTextFormat(t *testing.T) {
	s, svc, ctx := importBoard(t)
	data := contentFile(contentRow{title: "a", key: "SP-1", desc: "h1. x *y*", sprint: "Sprint 9", clon: "SP-2"},
		contentRow{title: "b", key: "SP-2"})
	a, err := svc.Import().Analyze(ctx, data, newTarget("spr"))
	store.Must(t, err)
	if a.TextFormat != "jira" || !a.HasSprints || len(a.LinkTypes) != 1 || a.LinkTypes[0].Value != "Cloners" {
		t.Fatalf("%+v", a)
	}
	o := newTarget("spr")
	o.SprintLabel, o.TextFormat, o.LinkTypes = true, "plain", map[string]string{"Cloners": "skip"}
	_, r := runImport(t, svc, ctx, data, o)
	if r.Links != 0 || notesOf(r.Notes)[issue.ImpLinkSkipped] != 1 {
		t.Errorf("%+v", r)
	}
	if count(t, s, "SELECT COUNT(*) FROM task_tags WHERE tag = 'sprint 9'") != 1 || count(t, s, "SELECT COUNT(*) FROM sprints") != 0 {
		t.Error("метка спринта")
	}
	if g := taskByKey(t, s, svc, ctx, "SP-1").desc; g != "h1. x *y*" {
		t.Errorf("как есть: %q", g)
	}
}

// Комментарии не должны стоить больше, чем задачи: 5000 задач и 15000 комментариев — меньше минуты на обеих базах.
func TestImportSpeedWithComments(t *testing.T) {
	if testing.Short() {
		t.Skip("долгий")
	}
	s, svc, ctx := importBoard(t)
	rows := make([]contentRow, 5000)
	text := strings.Repeat("comment *text* on BIG-7 with [a|https://example.org] ", 8)
	for i := range rows {
		rows[i] = contentRow{title: fmt.Sprintf("Task %d", i+1), key: fmt.Sprintf("BIG-%d", i+1), desc: "h1. Head\n* item\n",
			comments: []string{"02/Jan/26 10:00;ann;" + text, "03/Jan/26 10:00;bob;" + text, "04/Jan/26 10:00;ann;" + text},
			v1:       fmt.Sprintf("%d.0", i%20+1)}
		if i > 0 {
			rows[i].blockedBy = fmt.Sprintf("BIG-%d", i)
		}
	}
	data := contentFile(rows...)
	o := newTarget("big")
	start := time.Now()
	p, err := svc.Import().Preview(ctx, data, o)
	store.Must(t, err)
	planned := time.Since(start)
	o.Fingerprint = p.Fingerprint
	start = time.Now()
	r, err := svc.Import().Run(ctx, data, o)
	store.Must(t, err)
	took := time.Since(start)
	t.Logf("5000 задач, 15000 комментариев, 4999 связей: предпросмотр %v, импорт %v", planned, took)
	if r.Imported != 5000 || r.Comments != 15000 || r.Links != 4999 || took > time.Minute {
		t.Fatal(r.Imported, r.Comments, r.Links, took)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM notifications"); n != 0 {
		t.Error("уведомления", n)
	}
}

// Направление не зависит от порядка строк и от того, с какой стороны связь названа.
func TestImportLinkDirectionAndExistingCycle(t *testing.T) {
	a := contentRow{title: "A", key: "D-1", blocks1: "D-2"}
	b := contentRow{title: "B", key: "D-2", blockedBy: "D-1"}
	for name, rows := range map[string][]contentRow{
		"обе стороны":         {a, b},
		"обе, в ином порядке": {b, a},
		"только входящая":     {b, {title: "A", key: "D-1"}},
		"только исходящая":    {{title: "B", key: "D-2"}, a},
	} {
		s, svc, ctx := importBoard(t)
		_, r := runImport(t, svc, ctx, contentFile(rows...), newTarget("dir"))
		var src, dst string
		store.Must(t, s.DB.QueryRow(`SELECT x.title, y.title FROM task_links l JOIN tasks x ON x.id = l.src JOIN tasks y ON y.id = l.dst`).Scan(&src, &dst))
		if r.Links != 1 || src != "A" || dst != "B" {
			t.Errorf("%s: %d %s>%s", name, r.Links, src, dst)
		}
	}
	s, svc, ctx := importBoard(t)
	runImport(t, svc, ctx, contentFile(a, contentRow{title: "B", key: "D-2"}), newTarget("dir"))
	// D-1 → D-2 уже на доске: новая D-3 не может замкнуть D-2 → D-3 → D-1.
	_, r := runImport(t, svc, ctx, contentFile(contentRow{title: "C", key: "D-3", blocks1: "D-1", blockedBy: "D-2"}, a, b), intoExisting("dir"))
	if r.Links != 1 || notesOf(r.Notes)[issue.ImpLinkCycle] != 1 || count(t, s, "SELECT COUNT(*) FROM task_links") != 2 {
		t.Errorf("%+v %v", r.ImportCountsDTO, notesOf(r.Notes))
	}
}

// Связь, которую получает задача прежнего импорта: названа обоими ключами, записана в её журнал, никого не будит.
func TestImportLinkToEarlierIsListedAndJournaled(t *testing.T) {
	s, svc, ctx := importBoard(t)
	runImport(t, svc, ctx, contentFile(contentRow{title: "A", key: "EE-1"}), newTarget("early"))
	a := taskByKey(t, s, svc, ctx, "EE-1")
	_, err := s.DB.Exec(`UPDATE tasks SET assignee = 'watcher.one' WHERE id = ?`, a.id)
	store.Must(t, err)
	before := count(t, s, fmt.Sprintf("SELECT COUNT(*) FROM entries WHERE task_id = %d", a.id))
	for name, rows := range map[string]contentRow{
		"названа на новой":   {title: "B", key: "EE-2", blocks1: "EE-1"},
		"названа на прежней": {title: "C", key: "EE-3"},
	} {
		list := []contentRow{rows}
		if rows.key == "EE-3" {
			list = append(list, contentRow{title: "A", key: "EE-1", blocks1: "EE-3"})
		}
		p, r := runImport(t, svc, ctx, contentFile(list...), intoExisting("early"))
		for _, res := range [][]ImportNoteDTO{p.Notes, r.Notes} {
			if notesOf(res)[issue.ImpLinkEarlier] != 1 {
				t.Errorf("%s: %v", name, notesOf(res))
			}
		}
		want := rows.key + " blocks EE-1"
		if rows.key == "EE-3" {
			want = "EE-1 blocks EE-3"
		}
		if !strings.Contains(r.List, want) || !strings.Contains(p.List, want) {
			t.Errorf("%s: в списке нет %q: %s", name, want, r.List)
		}
	}
	rows, err := s.DB.Query(`SELECT text FROM entries WHERE task_id = ? AND kind = 'event' ORDER BY id`, a.id)
	store.Must(t, err)
	defer rows.Close()
	var events []string
	for rows.Next() {
		var x string
		store.Must(t, rows.Scan(&x))
		events = append(events, x)
	}
	rows.Close()
	all := strings.Join(events, "\n")
	if len(events) != before+2 || !strings.Contains(all, "Link added: blocked by EE-2") || !strings.Contains(all, "Link added: blocks EE-3") {
		t.Errorf("журнал прежней: %q", events)
	}
	if n := count(t, s, "SELECT COUNT(*) FROM notifications"); n != 0 {
		t.Errorf("уведомлений %d", n)
	}
}

// Ключи в тексте ведут на задачи с их нынешними ключами; чужую задачу ключ не открывает.
func TestImportKeysInText(t *testing.T) {
	text := "see KK-1, KK-2, KK-9 and `KK-1` https://example.org/browse/KK-1\n{code}KK-1{code}"
	file := contentFile(
		contentRow{title: "one", key: "KK-1", desc: text, comments: []string{"02/Jan/26 10:00;ann;after KK-2 and KK-9"}},
		contentRow{title: "two", key: "KK-2"},
	)
	check := func(name string, s *store.Store, svc *Service, ctx context.Context, key, desc, comment string) {
		t.Helper()
		got := taskByKey(t, s, svc, ctx, key)
		if got.desc != desc {
			t.Errorf("%s: %q, нужно %q", name, got.desc, desc)
		}
		if c := comments(t, s, got.id); len(c) != 1 || !strings.HasSuffix(c[0], "\n"+comment) {
			t.Errorf("%s: %q", name, c)
		}
	}
	const tail = " and `KK-1` https://example.org/browse/KK-1\n```\nKK-1\n```"

	// Номера сохранены — текст не меняется; неизвестный ключ своего префикса разорван.
	s, svc, ctx := importBoard(t)
	runImport(t, svc, ctx, file, newTarget("same"))
	check("номера сохранены", s, svc, ctx, "KK-1", "see KK-1, KK-2, KK-\u20609"+tail, "after KK-2 and KK-\u20609")

	// Префикс занят другим проектом.
	s, svc, ctx = importBoard(t)
	name := "Other"
	_, err := svc.Projects().Create(ctx, ProjectInputDTO{Key: "other", Name: &name, Prefix: &[]string{"KK"}[0]})
	store.Must(t, err)
	o := newTarget("taken")
	o.Target.Prefix = "NEW"
	runImport(t, svc, ctx, file, o)
	check("префикс занят", s, svc, ctx, "NEW-1", "see NEW-1, NEW-2, KK-\u20609"+tail, "after NEW-2 and KK-\u20609")

	// Номера не сохраняются.
	s, svc, ctx = importBoard(t)
	name = "Plain"
	_, err = svc.Projects().Create(ctx, ProjectInputDTO{Key: "plain", Name: &name, Prefix: &[]string{"PL"}[0]})
	store.Must(t, err)
	_, err = svc.Tasks().Create(ctx, TaskCreateDTO{Project: "plain", Title: "native"})
	store.Must(t, err)
	runImport(t, svc, ctx, file, intoExisting("plain"))
	check("номера не сохраняются", s, svc, ctx, "PL-2", "see PL-2, PL-3, KK-9"+tail, "after PL-3 and KK-9")

	// Одна строка перенумерована: её номер занят.
	s, svc, ctx = importBoard(t)
	runImport(t, svc, ctx, contentFile(contentRow{title: "zero", key: "KK-5"}), newTarget("renum"))
	_, err = svc.Tasks().Create(ctx, TaskCreateDTO{Project: "renum", Title: "native"}) // KK-6
	store.Must(t, err)
	runImport(t, svc, ctx, contentFile(
		contentRow{title: "one", key: "KK-7", desc: "KK-6 KK-5 KK-7", comments: []string{"02/Jan/26 10:00;ann;KK-6"}},
		contentRow{title: "taken", key: "KK-6"},
	), intoExisting("renum"))
	check("перенумерована", s, svc, ctx, "KK-7", "KK-8 KK-5 KK-7", "KK-8")
}
