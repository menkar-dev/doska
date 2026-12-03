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
	if resp, out := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/comments", srv.URL, id), huge, tok, js); resp.StatusCode != 400 || !strings.Contains(out, "1024 КБ") {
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
