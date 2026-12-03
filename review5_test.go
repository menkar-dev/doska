package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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
