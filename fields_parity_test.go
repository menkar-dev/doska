package main

import (
	"context"
	"crypto/sha1"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestFieldsParityDump — сверка «до и после» DOSKA-93 на копии живой базы. Включается переменными
// FIELDS_PARITY_DB (путь к копии taskboard.db) и FIELDS_PARITY_OUT (куда писать); обычный прогон пропускает.
// Не зависит от реестра: имена полей и запросы записаны здесь, так что тот же файл кладётся рядом с
// кодом master и даёт сравнимый вывод. Строки: запрос | число строк | хэш номеров | ошибка.
func TestFieldsParityDump(t *testing.T) {
	db, out := os.Getenv("FIELDS_PARITY_DB"), os.Getenv("FIELDS_PARITY_OUT")
	if db == "" || out == "" {
		t.Skip("FIELDS_PARITY_DB / FIELDS_PARITY_OUT не заданы")
	}
	s, err := OpenStore(db, 7*24*3600*1e9)
	if err != nil {
		t.Fatal(err)
	}
	freeStandardWorkflow(t, s)
	defer s.Close()
	ctx := context.Background()

	var qs []string
	fs, err := s.Filters(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		qs = append(qs, f.JQL)
	}
	// По каждому имени поля и классу операторов.
	enum := map[string][]string{
		"project": {"infra", "taskboard"}, "status": {"todo", "done", "in_progress"}, "category": {"active", "done"},
		"statuscategory": {"waiting"}, "type": {"bug", "task"}, "issuetype": {"story"}, "label": {"ui", "api"}, "labels": {"ui"},
		"tag": {"ui"}, "assignee": {"claude", "owner"}, "priority": {"P0", "P1"}, "sprint": {"1"}, "fixversion": {"1.0"},
		"version": {"1.0"}, "release": {"1.0"}, "parent": {"DOSKA-91", "224"},
	}
	var names []string
	for n := range enum {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, v := range enum[n] {
			qs = append(qs, fmt.Sprintf("%s = %q", n, v), fmt.Sprintf("%s != %q", n, v), fmt.Sprintf("%s IN (%q, \"x\")", n, v), fmt.Sprintf("%s NOT IN (%q)", n, v))
		}
		qs = append(qs, n+" IS EMPTY", n+" IS NOT EMPTY", n+" = EMPTY")
	}
	for _, n := range []string{"text", "title", "summary", "description"} {
		qs = append(qs, n+" ~ \"board\"", n+" !~ \"jql\"", n+" ~ \"Поле\"")
	}
	for _, n := range []string{"created", "updated", "resolved", "due", "start", "startdate"} {
		qs = append(qs, n+" >= -7d", n+" < -30d", n+" >= 2026-12-01", n+" >= startOfWeek()", n+" IS EMPTY", n+" IS NOT EMPTY")
	}
	for _, n := range []string{"key", "id", "issue", "issuekey"} {
		qs = append(qs, n+" = 226", n+" IN (1, 2, 3)", n+" = DOSKA-93", n+" > 200")
	}
	for _, n := range []string{"estimate", "points", "storypoints"} {
		qs = append(qs, n+" = 5", n+" >= 3", n+" < 2", n+" IS EMPTY", n+" IS NOT EMPTY")
	}
	qs = append(qs, "blocked = true", "blocked = false", "is: blocked", "is:blocked", "NOT is: blocked",
		"assignee = currentUser()", "sprint IN openSprints()", "sprint IN closedSprints()", "fixVersion IN releasedVersions()",
		"project = taskboard AND (status = todo OR status = in_progress) AND NOT label = ui")
	for _, o := range []string{"rank", "priority", "created", "updated", "key", "id", "due", "start", "startdate", "status", "category",
		"estimate", "points", "type", "assignee", "project", "title", "summary", "resolved"} {
		qs = append(qs, "project = taskboard ORDER BY "+o, "project = taskboard ORDER BY "+o+" DESC", "ORDER BY "+o+" DESC, key")
	}
	// Ошибки: тексты со сгенерированными перечнями полей.
	qs = append(qs, "nosuch = 1", "= 1", "project = ", "ORDER BY nosuch", "project = x ORDER BY", "is: nosuch", "rank = 1", "status > 1",
		"project = taskboard ORDER BY label", "project = nosuchproject")

	var b strings.Builder
	for _, q := range qs {
		res, err := s.Search(ctx, SearchInput{JQL: q, ArchivedProjects: true})
		if err != nil {
			fmt.Fprintf(&b, "%s | ERR | %v\n", q, err)
			continue
		}
		var ids []string
		for _, tk := range res.Tasks {
			ids = append(ids, fmt.Sprint(tk.ID))
		}
		fmt.Fprintf(&b, "%s | %d | %x\n", q, res.Total, sha1.Sum([]byte(strings.Join(ids, ","))))
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("запросов: %d (из них сохранённых фильтров: %d)", len(qs), len(fs))
}
