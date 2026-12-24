package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// pngBytes — заголовок PNG: DetectContentType узнаёт его по сигнатуре.
var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 40)...)

func filesStore(t *testing.T, max int64) (*store.Store, *httptest.Server) {
	t.Helper()
	s := store.NewTestStore(t)
	f, err := store.NewFiles(t.TempDir(), max, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s.Files = f
	h, err := newEnrollingHandler(s, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return s, srv
}

func upload(t *testing.T, srv *httptest.Server, task any, name string, body []byte, author string, want int) []byte {
	t.Helper()
	req, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/tasks/%v/attachments?author=%s", srv.URL, task, url.QueryEscape(author)), bytes.NewReader(body))
	if name != "" {
		req.Header.Set("X-Filename", url.PathEscape(name))
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("загрузка %q: %d, ждали %d: %s", name, resp.StatusCode, want, out)
	}
	return out
}

func filesIn(t *testing.T, dir string) int {
	ents, _ := os.ReadDir(dir)
	n := 0
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), ".") {
			n++
		}
	}
	return n
}

func TestAttachmentsOverREST(t *testing.T) {
	s, srv := filesStore(t, 1024)
	id := store.Mk(t, s, "с файлами", func(n *store.NewTask) { n.Project = "infra" })
	var png service.AttachmentDTO
	json.Unmarshal(upload(t, srv, "INF-1", "screen.png", pngBytes, "владелец", 201), &png)
	if png.Mime != "image/png" || !png.Image || png.Size != int64(len(pngBytes)) || png.Author != store.Owner() {
		t.Fatalf("png: %+v", png)
	}
	var html service.AttachmentDTO
	json.Unmarshal(upload(t, srv, id, "../../etc/x.html", []byte("<html><script>alert(1)</script></html>"), "владелец", 201), &html)
	if html.Name != "x.html" || html.Image {
		t.Fatalf("html: %+v", html)
	}
	// Тот же PNG ещё раз — строка новая, файл один.
	upload(t, srv, id, "again.png", pngBytes, "владелец", 201)
	if n := filesIn(t, s.Files.Dir); n != 2 {
		t.Fatalf("файлов в каталоге: %d, ждали 2 (дубль хранится один раз)", n)
	}
	// Отказы.
	upload(t, srv, id, "", []byte("x"), "владелец", 400)
	upload(t, srv, id, "big.bin", bytes.Repeat([]byte("a"), 1025), "владелец", 400)
	upload(t, srv, id, "empty.txt", nil, "владелец", 400)
	upload(t, srv, id, `bad"name.txt`, []byte("x"), "владелец", 400)
	upload(t, srv, 999, "x.txt", []byte("x"), "владелец", 404)
	if n := filesIn(t, s.Files.Dir); n != 2 {
		t.Fatalf("после отказов в каталоге %d файлов", n)
	}

	// Отдача: картинка inline, HTML — только скачать, всё в песочнице.
	resp, err := http.Get(srv.URL + png.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("png отдан: %v", resp.Header)
	}
	resp, _ = http.Get(srv.URL + html.URL)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") ||
		!strings.Contains(string(body), "<script>") {
		t.Fatalf("html отдан: %v", resp.Header)
	}
	var list struct {
		Attachments []service.AttachmentDTO `json:"items"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/INF-1/attachments", nil, 200), &list)
	if len(list.Attachments) != 3 {
		t.Fatalf("список: %+v", list)
	}
	call(t, srv, "GET", "/api/attachments/abc", nil, 400)
	call(t, srv, "GET", "/api/attachments/999", nil, 404)

	upload(t, srv, id, "<img src=x onerror=alert(1)>.txt", []byte("hi"), "владелец", 201)
	page := string(call(t, srv, "GET", "/browse/INF-1", nil, 200))
	if !strings.Contains(page, `class="thumb" src="`+png.URL+`"`) || !strings.Contains(page, "&lt;img src=x onerror=alert(1)&gt;.txt") || strings.Contains(page, "<img src=x") {
		t.Fatal("страница задачи: превью или экранирование")
	}
	if !store.LogHas(t, s, id, "Attachment: «screen.png»") {
		t.Fatal("нет события о вложении")
	}

	// Удаление владельцем (интерфейс) — любое.
	call(t, srv, "DELETE", fmt.Sprintf("/api/attachments/%d?author=владелец", html.ID), nil, 200)
	if !store.LogHas(t, s, id, "Attachment removed: «x.html»") {
		t.Fatal("нет события об удалении")
	}

	// Архив — только чтение.
	store.Must(t, store.ErrOnly(s.ArchiveProject(context.Background(), "infra", true, "test")))
	upload(t, srv, id, "late.txt", []byte("x"), "владелец", 400)
	call(t, srv, "DELETE", fmt.Sprintf("/api/attachments/%d?author=владелец", png.ID), nil, 400)
}

func TestAttachmentAuthorRulesAndGC(t *testing.T) {
	s, _ := filesStore(t, 1024)
	ctx := context.Background()
	id := store.Mk(t, s, "x", func(n *store.NewTask) { n.Project = "infra" })
	mine, err := s.Attach(ctx, id, "a.txt", "claude-a", strings.NewReader("aaa"))
	if err != nil {
		t.Fatal(err)
	}
	owners, _ := s.Attach(ctx, id, "o.txt", store.Owner(), strings.NewReader("ooo"))
	if err := s.DeleteAttachment(ctx, mine.ID, "claude-b", false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("чужое по токену: %v", err)
	}
	if err := s.DeleteAttachment(ctx, owners.ID, "claude-a", false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("владельца по токену: %v", err)
	}
	store.Must(t, s.DeleteAttachment(ctx, mine.ID, "claude-a", false))
	// Файл удалённого живёт срок копий; потом уходит.
	if n, _ := s.GCFiles(context.Background(), 0); n != 0 || filesIn(t, s.Files.Dir) != 2 {
		t.Fatalf("файл удалённого убран раньше срока: %d", n)
	}
	s.Files.Keep = 0
	if n, _ := s.GCFiles(context.Background(), 0); n != 1 || filesIn(t, s.Files.Dir) != 1 {
		t.Fatalf("после срока: убрано %d, осталось %d", n, filesIn(t, s.Files.Dir))
	}
	// Сирота упавшей загрузки (строки не было) — после grace.
	os.WriteFile(filepath.Join(s.Files.Dir, strings.Repeat("ab", 32)), []byte("z"), 0o600)
	if n, _ := s.GCFiles(context.Background(), time.Hour); n != 0 {
		t.Fatal("свежая сирота убрана")
	}
	if n, _ := s.GCFiles(context.Background(), 0); n != 1 {
		t.Fatal("сирота не убрана")
	}
	// Без каталога — понятный отказ.
	s.Files = nil
	if _, err := s.Attach(ctx, id, "b.txt", "claude-a", strings.NewReader("b")); !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "ATTACH_DIR") {
		t.Fatalf("без каталога: %v", err)
	}
}

func TestAttachmentsByBearerOverHTTP(t *testing.T) {
	srv, st := newSecureServer(t)
	f, _ := store.NewFiles(t.TempDir(), 1024, time.Hour)
	st.Files = f
	id := store.Mk(t, st, "x")
	own, _ := st.Attach(context.Background(), id, "o.txt", store.Owner(), strings.NewReader("o"))
	tok := bearer(testToken)
	fname := header("X-Filename", "a.txt")
	if resp, out := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/attachments", srv.URL, id), "data", tok, fname); resp.StatusCode != 403 {
		t.Fatalf("без author по токену: %d %s", resp.StatusCode, out)
	}
	resp, out := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/attachments?author=claude-a", srv.URL, id), "data", tok, fname)
	if resp.StatusCode != 201 {
		t.Fatalf("загрузка по токену: %d %s", resp.StatusCode, out)
	}
	if resp, _ := do(t, "DELETE", fmt.Sprintf("%s/api/attachments/%d?author=claude-a", srv.URL, own.ID), "", tok); resp.StatusCode != 403 {
		t.Fatalf("удаление вложения владельца по токену: %d", resp.StatusCode)
	}
	// Вход по cookie с чужого сайта — отказ (проверка источника).
	ck := login(t, srv)
	if resp, _ := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/attachments?author=владелец", srv.URL, id), "x", withCk(ck), fname,
		header("Origin", "http://evil.example"), header("Sec-Fetch-Site", "cross-site")); resp.StatusCode != 403 {
		t.Fatalf("загрузка с чужого сайта: %d", resp.StatusCode)
	}
}

func TestAttachmentsOverMCP(t *testing.T) {
	s, srv := filesStore(t, 1<<20)
	store.Mk(t, s, "x", func(n *store.NewTask) { n.Project = "infra" })
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "attach_file", "arguments": map[string]any{
		"author": "claude-test", "task": "INF-1", "name": "log.txt", "text": "строка лога\n"}}))
	if isErr || !strings.Contains(txt, `"mime": "text/plain; charset=utf-8"`) {
		t.Fatalf("attach_file text: %s", txt)
	}
	var a service.AttachmentDTO
	json.Unmarshal([]byte(txt), &a)
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "attach_file", "arguments": map[string]any{
		"author": "claude-test", "task": "INF-1", "name": "s.png", "content_base64": base64.StdEncoding.EncodeToString(pngBytes)}}))
	if isErr || !strings.Contains(txt, `"image": true`) {
		t.Fatalf("attach_file base64: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_attachment", "arguments": map[string]any{"id": a.ID, "include_content": true}}))
	if isErr || !strings.Contains(txt, "строка лога") {
		t.Fatalf("get_attachment: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "attach_file", "arguments": map[string]any{
		"author": "claude-test", "task": "INF-1", "name": "x", "text": "a", "content_base64": "YQ=="}}))
	if !isErr {
		t.Fatalf("оба содержимых: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_task", "arguments": map[string]any{"id": "INF-1"}}))
	if isErr || !strings.Contains(txt, `"attachments": [`) || !strings.Contains(txt, "log.txt") {
		t.Fatalf("get_task без вложений: %.300s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "delete_attachment", "arguments": map[string]any{"author": "claude-other", "id": a.ID}}))
	if !isErr {
		t.Fatalf("чужое через MCP: %s", txt)
	}
	if _, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "delete_attachment", "arguments": map[string]any{"author": "claude-test", "id": a.ID}})); isErr {
		t.Fatal("своё через MCP")
	}
}
