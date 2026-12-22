package web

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

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// загрузка с Content-Type: application/json по токену. Автор — только из ?author=
// (тело «JSON» с другим автором не подменяет владельца), а файл больше 1 МБ
// хранится целиком, не обрезается.
func TestBearerJSONUploadJudgedByQueryAuthor(t *testing.T) {
	srv, st := newSecureServer(t)
	f, _ := store.NewFiles(t.TempDir(), 4<<20, time.Hour)
	st.Files = f
	id := store.Mk(t, st, "x")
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
	var a service.AttachmentDTO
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
	id := store.Mk(t, s, "x")
	a1, err := s.Attach(ctx, id, "a.bin", "claude-a", bytes.NewReader(bytes.Repeat([]byte("a"), 1000)))
	store.Must(t, err)
	if _, err := s.Attach(ctx, id, "b.bin", "claude-a", bytes.NewReader(bytes.Repeat([]byte("b"), 1000))); !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "ATTACH_TOTAL_MB") {
		t.Fatalf("сверх квоты: %v", err)
	}
	if n := filesIn(t, s.Files.Dir); n != 1 {
		t.Fatalf("отвергнутый файл остался: %d файлов", n)
	}
	// Тот же файл ещё раз — места не занимает, принимается.
	if _, err := s.Attach(ctx, id, "a-copy.bin", "claude-a", bytes.NewReader(bytes.Repeat([]byte("a"), 1000))); err != nil {
		t.Fatalf("дубль сверх квоты: %v", err)
	}
	store.Must(t, s.DeleteAttachment(ctx, a1.ID, "claude-a", false))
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
		store.Must(t, os.WriteFile(p, []byte("x"), 0o600))
		store.Must(t, os.Chtimes(p, at, at))
	}
	hexName := func(c string) string { return strings.Repeat(c, 64) }
	write("notes.txt", old)             // чужой файл
	write(strings.Repeat("g", 64), old) // не наш формат (не hex)
	store.Must(t, os.Mkdir(filepath.Join(dir, "sub"), 0o750))
	write(hexName("a"), old)        // давняя сирота — уходит
	write(hexName("b"), time.Now()) // свежий файл без строки: как после восстановления старой базы
	write(".upload-123", old)       // недописанная загрузка
	if n, err := s.GCFiles(context.Background(), time.Hour); err != nil || n != 2 {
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
	if n, _ := s.GCFiles(context.Background(), time.Hour); n != 0 {
		t.Fatal("файл моложе самого старого снимка убран")
	}
	s.Files.Oldest = nil
	if n, _ := s.GCFiles(context.Background(), time.Hour); n != 1 {
		t.Fatal("без снимков файл старше Keep не убран")
	}
}

func TestBackupCarriesAttachments(t *testing.T) {
	store.SkipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	s, _ := filesStore(t, 1024)
	ctx := context.Background()
	id := store.Mk(t, s, "x")
	a, err := s.Attach(ctx, id, "a.txt", "claude-a", strings.NewReader("содержимое"))
	store.Must(t, err)
	dir := t.TempDir()
	b := store.NewBackups(s, dir, 1)
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.Local)
	b.Now = func() time.Time { return at }
	st, err := b.Run(ctx)
	if err != nil || st.AttachFiles == nil || *st.AttachFiles != 1 {
		t.Fatalf("снимок: %+v %v", st, err)
	}
	first := filepath.Join(dir, store.FilesDir(st.File))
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

func TestHistoryFrozenAndOwnerPurge(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"})))
	id := store.Mk(t, st, "x", func(n *store.NewTask) { n.Project = "infra"; n.Author = store.Owner() })
	c, _ := st.Comment(ctx, id, "claude-a", "токен sk-секрет")
	_, err := st.EditComment(ctx, c.ID, "claude-a", "убрал", false)
	store.Must(t, err)
	var event int64
	st.DB.QueryRow(`SELECT id FROM entries WHERE task_id = ? AND kind = 'event' LIMIT 1`, id).Scan(&event)

	// Мимо кода: историю не переписать и не удалить, время записи не сдвинуть.
	for _, q := range []string{
		`UPDATE entry_revisions SET text = 'подмена'`,
		`UPDATE entry_revisions SET author = 'кто-то'`,
		`DELETE FROM entry_revisions`,
		fmt.Sprintf(`UPDATE entries SET at = '2020-01-01T00:00:00.000Z' WHERE id = %d`, event),
		fmt.Sprintf(`UPDATE entries SET at = '2020-01-01T00:00:00.000Z' WHERE id = %d`, c.ID),
	} {
		if _, err := st.DB.Exec(q); err == nil {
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
	store.Must(t, err)
	if len(revs) != 1 || revs[0].Text != "" || revs[0].PurgedAt == "" || revs[0].Author != "claude-a" {
		t.Fatalf("после стирания: %+v", revs)
	}
	log := store.LogText(t, st, id)
	if !strings.Contains(log, "erased the history of comment") || strings.Contains(log, "sk-секрет") {
		t.Fatalf("событие о стирании: %s", log)
	}
	var left int
	st.DB.QueryRow(`SELECT COUNT(*) FROM entry_revisions WHERE text LIKE '%sk-%'`).Scan(&left)
	if left != 0 {
		t.Fatal("секрет остался в истории")
	}
	if resp, _ := do(t, "DELETE", fmt.Sprintf("%s/api/comments/%d/history", srv.URL, c.ID), "", withCk(ck), org); resp.StatusCode != 400 {
		t.Fatalf("повторное стирание: %d", resp.StatusCode)
	}
	tk, err := st.Get(ctx, id)
	store.Must(t, err)
	_, page := do(t, "GET", srv.URL+tk.URL(), "", withCk(ck))
	if !strings.Contains(page, "text erased by the owner") || strings.Contains(page, "data-history-purge") {
		t.Fatal("страница после стирания")
	}
	// Удаление проекта уносит историю каскадом — триггер этому не мешает.
	store.Must(t, st.DeleteProject(ctx, "infra", 1, "test"))
	var n int
	st.DB.QueryRow(`SELECT COUNT(*) FROM entry_revisions`).Scan(&n)
	if n != 0 {
		t.Fatalf("история удалённого проекта: %d", n)
	}
}
