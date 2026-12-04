package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Блокер ревью Э3: загрузка с Content-Type: application/json по токену.
// Автор — только из ?author= (тело «JSON» с другим автором не подменяет
// владельца), а файл больше 1 МБ хранится целиком, не обрезается.
func TestBearerJSONUploadJudgedByQueryAuthor(t *testing.T) {
	srv, st := newSecureServer(t)
	f, _ := NewFiles(t.TempDir(), 4<<20, time.Hour)
	st.Files = f
	id := mk(t, st, "x")
	tok, js := bearer(testToken), header("Content-Type", "application/json")
	fname := header("X-Filename", "data.json")
	// Владелец в запросе, «бот» в теле — отказ: подменить владельца нельзя.
	body := `{"author":"claude-bot","data":"x"}`
	if resp, out := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/attachments?author=владелец", srv.URL, id), body, tok, js, fname); resp.StatusCode != 403 {
		t.Fatalf("владелец в запросе по токену: %d %s", resp.StatusCode, out)
	}
	// Без автора в запросе — тоже отказ, что бы ни было в теле.
	if resp, _ := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/attachments", srv.URL, id), body, tok, js, fname); resp.StatusCode != 403 {
		t.Fatalf("без author по токену: %d", resp.StatusCode)
	}
	// 2 МБ «JSON» — хранится целиком.
	big := `{"author":"владелец","pad":"` + strings.Repeat("a", 2<<20) + `"}`
	resp, out := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/attachments?author=claude-a", srv.URL, id), big, tok, js, fname)
	if resp.StatusCode != 201 {
		t.Fatalf("большой JSON-файл: %d %.200s", resp.StatusCode, out)
	}
	var a Attachment
	json.Unmarshal([]byte(out), &a)
	if a.Size != int64(len(big)) || a.Author != "claude-a" {
		t.Fatalf("файл обрезан или автор подменён: %d из %d, %s", a.Size, len(big), a.Author)
	}
	// Обычный JSON больше 1 МБ — понятный отказ, а не обрезанный разбор.
	huge := `{"author":"claude-a","text":"` + strings.Repeat("a", 1<<20) + `"}`
	if resp, out := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/comments", srv.URL, id), huge, tok, js); resp.StatusCode != 400 || !strings.Contains(out, "1024 KB") {
		t.Fatalf("JSON больше 1 МБ: %d %.200s", resp.StatusCode, out)
	}
}

func TestMCPBodyCapped(t *testing.T) {
	s, srv := filesStore(t, 1<<20) // потолок /mcp ≈ 1 МБ × 4/3 + 1 МБ
	_ = s
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"attach_file","arguments":{"author":"claude-a","task":1,"name":"x","content_base64":"` +
		strings.Repeat("A", 3<<20) + `"}}}`
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode < 400 {
		t.Fatalf("тело /mcp больше потолка принято: %d", resp.StatusCode)
	}
}

func TestAttachTotalQuota(t *testing.T) {
	s, _ := filesStore(t, 1024)
	s.Files.Total = 1500
	ctx := context.Background()
	id := mk(t, s, "x")
	a1, err := s.Attach(ctx, id, "a.bin", "claude-a", bytes.NewReader(bytes.Repeat([]byte("a"), 1000)))
	must(t, err)
	if _, err := s.Attach(ctx, id, "b.bin", "claude-a", bytes.NewReader(bytes.Repeat([]byte("b"), 1000))); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "ATTACH_TOTAL_MB") {
		t.Fatalf("сверх квоты: %v", err)
	}
	if n := filesIn(t, s.Files.Dir); n != 1 {
		t.Fatalf("отвергнутый файл остался: %d файлов", n)
	}
	// Тот же файл ещё раз — места не занимает, принимается.
	if _, err := s.Attach(ctx, id, "a-copy.bin", "claude-a", bytes.NewReader(bytes.Repeat([]byte("a"), 1000))); err != nil {
		t.Fatalf("дубль сверх квоты: %v", err)
	}
	must(t, s.DeleteAttachment(ctx, a1.ID, "claude-a", false))
	if n := filesIn(t, s.Files.Dir); n != 1 {
		t.Fatal("файл с живой ссылкой удалён")
	}
}

func TestGCTouchesOnlyContentFilesAndRespectsRestore(t *testing.T) {
	s, _ := filesStore(t, 1024)
	dir := s.Files.Dir
	old := time.Now().Add(-48 * time.Hour)
	write := func(name string, at time.Time) {
		p := filepath.Join(dir, name)
		must(t, os.WriteFile(p, []byte("x"), 0o600))
		must(t, os.Chtimes(p, at, at))
	}
	hexName := func(c string) string { return strings.Repeat(c, 64) }
	write("notes.txt", old)             // чужой файл
	write(strings.Repeat("g", 64), old) // не наш формат (не hex)
	must(t, os.Mkdir(filepath.Join(dir, "sub"), 0o750))
	write(hexName("a"), old)        // давняя сирота — уходит
	write(hexName("b"), time.Now()) // свежий файл без строки: как после восстановления старой базы
	write(".upload-123", old)       // недописанная загрузка
	if n, err := s.GCFiles(time.Hour); err != nil || n != 2 {
		t.Fatalf("уборка: %d %v", n, err)
	}
	for _, keep := range []string{"notes.txt", strings.Repeat("g", 64), "sub", hexName("b")} {
		if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
			t.Fatalf("%s удалён: %v", keep, err)
		}
	}
	// Срок — не меньше возраста самого старого снимка.
	write(hexName("c"), time.Now().Add(-5*24*time.Hour))
	s.Files.Oldest = func() time.Time { return time.Now().Add(-10 * 24 * time.Hour) }
	if n, _ := s.GCFiles(time.Hour); n != 0 {
		t.Fatal("файл моложе самого старого снимка убран")
	}
	s.Files.Oldest = nil
	if n, _ := s.GCFiles(time.Hour); n != 1 {
		t.Fatal("без снимков файл старше Keep не убран")
	}
}

func TestCheckAttachDir(t *testing.T) {
	base := t.TempDir()
	db, bk := filepath.Join(base, "data"), filepath.Join(base, "data", "backups")
	for dir, bad := range map[string]bool{
		filepath.Join(base, "data", "attachments"): false,
		filepath.Join(base, "files"):               false,
		db:                                         true, // совпадает с каталогом базы
		bk:                                         true, // совпадает с каталогом копий
		base:                                       true, // содержит оба
	} {
		if err := CheckAttachDir(dir, db, bk); (err != nil) != bad {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

func TestBackupCarriesAttachments(t *testing.T) {
	skipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	s, _ := filesStore(t, 1024)
	ctx := context.Background()
	id := mk(t, s, "x")
	a, err := s.Attach(ctx, id, "a.txt", "claude-a", strings.NewReader("содержимое"))
	must(t, err)
	dir := t.TempDir()
	b := NewBackups(s, dir, 1)
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.Local)
	b.now = func() time.Time { return at }
	st, err := b.Run(ctx)
	if err != nil || st.AttachFiles == nil || *st.AttachFiles != 1 {
		t.Fatalf("снимок: %+v %v", st, err)
	}
	first := filepath.Join(dir, filesDir(st.File))
	got, err := os.ReadFile(filepath.Join(first, a.SHA256))
	if err != nil || string(got) != "содержимое" {
		t.Fatalf("файл в снимке: %q %v", got, err)
	}
	if o := b.Oldest(); !o.Equal(at.Truncate(time.Second)) {
		t.Fatalf("самый старый снимок: %v", o)
	}
	// Ротация уносит и каталог файлов.
	at = at.Add(time.Hour)
	if _, err := b.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatalf("каталог файлов старого снимка остался: %v", err)
	}
}

func TestUnknownMentionAndPrune(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := mk(t, s, "x", func(n *NewTask) { n.Author = owner })
	s.Comment(ctx, id, "claude-a", "@кто-угодно @api @неизвестно @владелец")
	var rows int
	s.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE who <> ?`, owner).Scan(&rows)
	if rows != 0 {
		t.Fatalf("уведомления неизвестным: %d", rows)
	}
	if ns := inbox(t, s, owner); len(ns) != 1 || ns[0].Kind != "mention" {
		t.Fatalf("владелец: %+v", ns)
	}
	// Непрочитанные агента старше 30 дней уходят, владельца — нет.
	s.Comment(ctx, id, owner, "агенту")
	mustExec(t, s.db, `UPDATE notifications SET at = '2020-01-01T00:00:00.000Z'`)
	if n, err := s.PruneNotifications(90); err != nil || n != 1 {
		t.Fatalf("уборка непрочитанных агента: %d %v", n, err)
	}
	if u, _ := s.Unread(ctx, owner); u != 1 {
		t.Fatal("непрочитанное владельца убрано")
	}
}

func TestBulkWakesEveryWatcher(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	var ids []int64
	for i := 0; i < 3; i++ {
		id := mk(t, s, fmt.Sprint("t", i), func(n *NewTask) { n.Author = owner; n.Assignee = "claude-a" })
		_, err := s.Watch(ctx, id, "claude-w", true)
		must(t, err)
		ids = append(ids, id)
	}
	count := func(who string) int {
		var n int
		s.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE who = ?`, who).Scan(&n)
		return n
	}
	before := map[string]int{owner: count(owner), "claude-a": count("claude-a"), "claude-w": count("claude-w")}
	_, err := s.BulkEdit(ctx, BulkInput{IDs: ids, Priority: "P0", Author: "claude-a"})
	must(t, err)
	if d := count(owner) - before[owner]; d != 3 {
		t.Fatalf("владелец: +%d, ждали +3", d)
	}
	if d := count("claude-w") - before["claude-w"]; d != 3 {
		t.Fatalf("подписчик: +%d, ждали +3", d)
	}
	if d := count("claude-a") - before["claude-a"]; d != 0 {
		t.Fatalf("автор пакетной правки разбужен: +%d", d)
	}
}

func TestMigration19DropsServiceWatchers(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v18.db")
	db := migrateTo(t, path, 18)
	mustExec(t, db, `INSERT INTO tasks(id, title, status, priority, rank, created_at, updated_at, search)
		VALUES (1, 't', 'backlog', 2, 'm', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', 't')`)
	mustExec(t, db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (1, 'event', 'api', 'Создана', '2026-01-01T00:00:00.000Z')`)
	mustExec(t, db, `INSERT INTO watchers(task_id, who, since) VALUES (1, 'неизвестно', 'x'), (1, 'claude-b', 'x')`)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v18 → v19: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v18-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
	if w := whoWatches(t, s, 1); len(w) != 1 || w[0] != "claude-b" {
		t.Fatalf("наблюдатели после чистки: %q", w)
	}
	// Запись без автора («api») больше не делает «api» наблюдателем.
	id, err := s.Create(context.Background(), NewTask{Title: "y"})
	must(t, err)
	if w := whoWatches(t, s, id.ID); len(w) != 0 {
		t.Fatalf("api следит: %q", w)
	}
}

func TestHistoryFrozenAndOwnerPurge(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	must(t, errOnly(st.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"})))
	id := mk(t, st, "x", func(n *NewTask) { n.Project = "infra"; n.Author = owner })
	c, _ := st.Comment(ctx, id, "claude-a", "токен sk-секрет")
	_, err := st.EditComment(ctx, c.ID, "claude-a", "убрал", false)
	must(t, err)
	var event int64
	st.db.QueryRow(`SELECT id FROM entries WHERE task_id = ? AND kind = 'event' LIMIT 1`, id).Scan(&event)

	// Мимо кода: историю не переписать и не удалить, время записи не сдвинуть.
	for _, q := range []string{
		`UPDATE entry_revisions SET text = 'подмена'`,
		`UPDATE entry_revisions SET author = 'кто-то'`,
		`DELETE FROM entry_revisions`,
		fmt.Sprintf(`UPDATE entries SET at = '2020-01-01T00:00:00.000Z' WHERE id = %d`, event),
		fmt.Sprintf(`UPDATE entries SET at = '2020-01-01T00:00:00.000Z' WHERE id = %d`, c.ID),
	} {
		if _, err := st.db.Exec(q); err == nil {
			t.Fatalf("прошло мимо триггера: %s", q)
		}
	}

	// Стереть по токену нельзя никогда.
	if resp, _ := do(t, "DELETE", fmt.Sprintf("%s/api/comments/%d/history?author=claude-a", srv.URL, c.ID), "", bearer(testToken)); resp.StatusCode != 403 {
		t.Fatalf("стирание по токену: %d", resp.StatusCode)
	}
	ck := login(t, srv)
	org := header("Origin", srv.URL)
	if resp, out := do(t, "DELETE", fmt.Sprintf("%s/api/comments/%d/history", srv.URL, c.ID), "", withCk(ck), org); resp.StatusCode != 200 || !strings.Contains(out, `"purged":1`) {
		t.Fatalf("стирание владельцем: %d %s", resp.StatusCode, out)
	}
	_, revs, err := st.CommentHistory(ctx, c.ID)
	must(t, err)
	if len(revs) != 1 || revs[0].Text != "" || revs[0].PurgedAt == "" || revs[0].Author != "claude-a" {
		t.Fatalf("после стирания: %+v", revs)
	}
	log := logText(t, st, id)
	if !strings.Contains(log, "стёр историю комментария") || strings.Contains(log, "sk-секрет") {
		t.Fatalf("событие о стирании: %s", log)
	}
	var left int
	st.db.QueryRow(`SELECT COUNT(*) FROM entry_revisions WHERE text LIKE '%sk-%'`).Scan(&left)
	if left != 0 {
		t.Fatal("секрет остался в истории")
	}
	if resp, _ := do(t, "DELETE", fmt.Sprintf("%s/api/comments/%d/history", srv.URL, c.ID), "", withCk(ck), org); resp.StatusCode != 400 {
		t.Fatalf("повторное стирание: %d", resp.StatusCode)
	}
	tk, err := st.Get(ctx, id)
	must(t, err)
	_, page := do(t, "GET", srv.URL+tk.URL(), "", withCk(ck))
	if !strings.Contains(page, "text erased by the owner") || strings.Contains(page, "data-history-purge") {
		t.Fatal("страница после стирания")
	}
	// Удаление проекта уносит историю каскадом — триггер этому не мешает.
	must(t, st.DeleteProject(ctx, "infra", 1, "test"))
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM entry_revisions`).Scan(&n)
	if n != 0 {
		t.Fatalf("история удалённого проекта: %d", n)
	}
}

func TestFlowRevOnlyOnRealChange(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := mk(t, s, "x")
	rev := func() int {
		var n int
		s.db.QueryRow(`SELECT n FROM flow_rev`).Scan(&n)
		return n
	}
	r0 := rev()
	_, err := s.Update(ctx, id, Patch{Title: ptr("другой заголовок"), Author: "test"})
	must(t, err)
	if rev() != r0 {
		t.Fatal("правка заголовка тронула счётчик flow")
	}
	setStatus(t, s, id, "done")
	if rev() == r0 {
		t.Fatal("смена статуса не тронула счётчик flow")
	}
}
