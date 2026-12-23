package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// raw — запрос без проверки кода: код и тело ответа.
func raw(t *testing.T, url, method, path string, body any) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url+path, rd)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// Ошибка #93: неизвестные поля молча пропускались, а PATCH отвечал 200.
func TestUnknownFieldsRefused(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x"}, 201)
	for _, c := range []struct{ method, path string }{
		{"PATCH", "/api/tasks/1"}, {"POST", "/api/tasks"}, {"POST", "/api/tasks/1/comments"},
		{"POST", "/api/tasks/bulk"}, {"POST", "/api/projects"}, {"POST", "/api/filters"},
	} {
		code, out := raw(t, srv.URL, c.method, c.path, map[string]any{"colour": "red"})
		if code != 400 || !strings.Contains(out, "unknown field") || !strings.Contains(out, "colour") {
			t.Fatalf("%s %s с неизвестным полем: %d %s", c.method, c.path, code, out)
		}
	}
	// MCP: неизвестный аргумент инструмента — ошибка, а не тишина.
	res := mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{"id": 1, "author": "claude-a", "colour": "red"}})
	if out := fmt.Sprint(res); !strings.Contains(out, "colour") {
		t.Fatalf("MCP с неизвестным аргументом: %s", out)
	}
}

func TestPatchParent(t *testing.T) {
	srv := newTestServer(t)
	for _, n := range []string{"эпик", "другой", "задача"} {
		call(t, srv, "POST", "/api/tasks", map[string]any{"title": n}, 201)
	}
	parentOf := func() string {
		var tk struct {
			Parent int64 `json:"parent"`
		}
		json.Unmarshal(call(t, srv, "GET", "/api/tasks/3", nil, 200), &tk)
		if tk.Parent == 0 {
			return "-"
		}
		return fmt.Sprint(tk.Parent)
	}
	call(t, srv, "PATCH", "/api/tasks/3", map[string]any{"parent": 1, "author": "claude-a"}, 200)
	if p := parentOf(); p != "1" {
		t.Fatalf("родитель после parent=1: %s", p)
	}
	call(t, srv, "PATCH", "/api/tasks/3", map[string]any{"parent": "#2", "author": "claude-a"}, 200)
	if p := parentOf(); p != "2" {
		t.Fatalf("родитель после смены: %s", p)
	}
	// Цикл и несуществующий — отказ, родитель прежний.
	call(t, srv, "PATCH", "/api/tasks/2", map[string]any{"parent": 3, "author": "claude-a"}, 400)
	call(t, srv, "PATCH", "/api/tasks/3", map[string]any{"parent": 99, "author": "claude-a"}, 404)
	if p := parentOf(); p != "2" {
		t.Fatalf("родитель после отказов: %s", p)
	}
	call(t, srv, "PATCH", "/api/tasks/3", map[string]any{"parent": nil, "author": "claude-a"}, 200)
	if p := parentOf(); p != "-" {
		t.Fatalf("родитель после снятия: %s", p)
	}
	// То же через MCP.
	if txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task",
		"arguments": map[string]any{"id": 3, "author": "claude-a", "parent": "1"}})); isErr {
		t.Fatalf("update_task parent: %s", txt)
	}
	if p := parentOf(); p != "1" {
		t.Fatalf("родитель через MCP: %s", p)
	}
}

// Каждая форма интерфейса шлёт только поля, которые сервер знает: строгий
// разбор не должен сломать ни одну. Коды не проверяются — только что отказ
// (если он есть) не про неизвестное поле.
func TestUIPayloadsKnown(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "web", Author: "test"})))
	ck := login(t, srv)
	org := header("Origin", srv.URL)
	send := func(method, path string, body map[string]any) {
		t.Helper()
		body["author"] = store.Owner()
		b, _ := json.Marshal(body)
		_, out := do(t, method, srv.URL+path, string(b), withCk(ck), org, header("Content-Type", "application/json"))
		if strings.Contains(out, "unknown field") || strings.Contains(out, "JSON:") {
			t.Fatalf("%s %s: %s", method, path, out)
		}
	}
	send("POST", "/api/tasks", map[string]any{"title": "a", "estimate": "3", "priority": "P2", "project": "web", "tags": []string{}, "type": "task", "value": "5", "create_labels": true})
	send("POST", "/api/tasks", map[string]any{"title": "b", "parent": 1, "priority": "P2", "project": "web", "tags": []string{}, "type": "subtask", "estimate": "1"})
	send("PATCH", "/api/tasks/1", map[string]any{"assignee": "", "description": "d", "due": "", "estimate": "2", "estimate_hours": "1",
		"fix_version": "", "priority": "P1", "project": "web", "refs": "", "remaining_hours": "", "sprint": "", "start_date": "",
		"status": "todo", "tags": []string{}, "title": "a2", "type": "task", "value": "1", "if_updated_at": "", "create_labels": true, "comment": "c"})
	send("POST", "/api/tasks/bulk", map[string]any{"ids": []int{1}, "assignee": "", "priority": "P2", "sprint": "", "fix_version": "", "add_labels": []string{}, "remove_labels": []string{}})
	send("POST", "/api/tasks/bulk", map[string]any{"ids": []int{1}, "status": "todo"})
	send("POST", "/api/tasks/bulk", map[string]any{"ids": []int{1}, "category": "active"})
	send("POST", "/api/tasks/1/comments", map[string]any{"text": "t"})
	send("POST", "/api/tasks/1/worklog", map[string]any{"comment": "", "day": "", "remaining_hours": 1, "time": "1h"})
	send("POST", "/api/tasks/1/links", map[string]any{"to": "2", "type": "relates_to"})
	send("POST", "/api/tasks/1/move", map[string]any{"before": 2})
	send("POST", "/api/tasks/1/watch", map[string]any{"watch": true})
	send("POST", "/api/notifications/read", map[string]any{"all": true})
	send("POST", "/api/notifications/read", map[string]any{"ids": []int{1}})
	send("POST", "/api/filters", map[string]any{"jql": "status = todo", "name": "f"})
	send("POST", "/api/projects/web/versions", map[string]any{"description": "", "name": "1.0", "release_date": "", "start_date": ""})
	send("PATCH", "/api/versions/1", map[string]any{"description": "", "name": "1.0", "release_date": "", "start_date": ""})
	send("POST", "/api/versions/1/release", map[string]any{"move_to": "none"})
	send("POST", "/api/versions/1/unrelease", map[string]any{})
	send("POST", "/api/sprints", map[string]any{"capacity": 0, "end_date": "", "goal": "", "name": "s1", "start_date": ""})
	send("PATCH", "/api/sprints/1", map[string]any{"capacity": 1, "end_date": "", "name": "s1", "start_date": ""})
	send("POST", "/api/sprints/1/start", map[string]any{"end_date": "", "goal": ""})
	send("POST", "/api/sprints/1/complete", map[string]any{"move_to": "none"})
	send("POST", "/api/projects", map[string]any{"color": "#123456", "key": "p2", "name": "P2", "prefix": "PTWO", "workflow_id": 1})
	send("PATCH", "/api/projects/p2", map[string]any{"name": "P", "color": "#123456", "prefix": "PTW"})
	send("POST", "/api/projects/p2/workflow", map[string]any{"workflow_id": 1, "dry_run": true})
	send("POST", "/api/projects/p2/workflow", map[string]any{"workflow_id": 1, "mapping": map[string]string{}})
	send("POST", "/api/projects/p2/archive", map[string]any{"confirm": true})
	send("POST", "/api/projects/p2/unarchive", map[string]any{})
	send("POST", "/api/workflows", map[string]any{"name": "w", "copy_from": 1})
	send("PUT", "/api/workflows/1", map[string]any{"name": "w", "dry_run": true, "mapping": map[string]string{},
		"statuses":    []map[string]any{{"key": "todo", "label": "К", "color": "#000000", "category": "backlog", "waits_owner": true, "wip": 1}},
		"transitions": []map[string]any{{"from": "todo", "to": "todo"}}})
	send("POST", "/api/labels", map[string]any{"color": "#123456", "description": "", "key": "l1", "name": "L"})
	send("PATCH", "/api/labels/l1", map[string]any{"name": "L", "color": "#123456", "description": "d"})
	send("POST", "/api/labels/l1/merge", map[string]any{"into": "l2"})
	send("PATCH", "/api/comments/1", map[string]any{"text": "x"})
}

// Ревью: автор из тела и из адреса — один; расходятся — 400; DELETE берёт
// автора из тела так же, как из адреса.
func TestOneAuthor(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	json1 := header("Content-Type", "application/json")
	resp, out := do(t, "POST", srv.URL+"/api/workflows", `{"name":"временный","copy_from":1,"author":"claude-wf"}`, bearer(testToken), json1)
	if resp.StatusCode != 201 {
		t.Fatalf("процесс: %d %s", resp.StatusCode, out)
	}
	var wf struct{ ID int64 }
	json.Unmarshal([]byte(out), &wf)
	// Охрана видела бы «bot», журнал записал бы владельца.
	resp, out = do(t, "DELETE", fmt.Sprintf("%s/api/workflows/%d?author=%s", srv.URL, wf.ID, store.Owner()), `{"author":"bot"}`, bearer(testToken), json1)
	if resp.StatusCode != 400 || !strings.Contains(out, "differ") {
		t.Fatalf("автор в адресе и теле разный: %d %s", resp.StatusCode, out)
	}
	// Автор только в теле DELETE — его и пишут в журнал настроек.
	resp, out = do(t, "DELETE", fmt.Sprintf("%s/api/workflows/%d", srv.URL, wf.ID), `{"author":"claude-del"}`, bearer(testToken), json1)
	if resp.StatusCode != 200 {
		t.Fatalf("удаление с автором в теле: %d %s", resp.StatusCode, out)
	}
	audit, err := st.Audit(ctx, 5)
	store.Must(t, err)
	if len(audit) == 0 || audit[0].Author != "claude-del" {
		t.Fatalf("журнал настроек: %+v", audit)
	}
	// Автор только в адресе — его получает и тело (комментарий).
	id := store.Mk(t, st, "x")
	resp, out = do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/comments?author=claude-q", srv.URL, id), `{"text":"привет"}`, bearer(testToken), json1)
	if resp.StatusCode != 201 || !strings.Contains(out, `"author":"claude-q"`) {
		t.Fatalf("автор из адреса в тело: %d %s", resp.StatusCode, out)
	}
}

// Ревью: квота — по строкам. Файл без строк (его держат старые снимки) не
// даёт обойти её повторной загрузкой того же содержимого.
func TestQuotaByRowsNotDisk(t *testing.T) {
	s, _ := filesStore(t, 4096)
	s.Files.Total = 1000
	ctx := context.Background()
	id := store.Mk(t, s, "x")
	big := bytes.Repeat([]byte("q"), 2000)
	sum := sha256.Sum256(big)
	store.Must(t, os.WriteFile(filepath.Join(s.Files.Dir, hex.EncodeToString(sum[:])), big, 0o640))
	if _, err := s.Attach(ctx, id, "big.bin", "claude-a", bytes.NewReader(big)); err == nil || !strings.Contains(err.Error(), "ATTACH_TOTAL_MB") {
		t.Fatalf("файл на диске без строк обошёл квоту: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Files.Dir, hex.EncodeToString(sum[:]))); err != nil {
		t.Fatal("отказ удалил чужой (снимочный) файл")
	}
}

// Ревью: откат одной загрузки не удаляет файл, на который ссылается
// параллельная загрузка того же содержимого.
func TestConcurrentSameContentRollback(t *testing.T) {
	s, _ := filesStore(t, 4096)
	ctx := context.Background()
	good := store.Mk(t, s, "куда можно")
	full := store.Mk(t, s, "куда нельзя")
	for i := 0; i < store.AttachPerTask; i++ {
		store.MustExec(t, s.DB, fmt.Sprintf(`INSERT INTO attachments(task_id, name, mime, size, sha256, author, created_at)
			VALUES (%d, 'f%d', 'text/plain', 1, '%s', 'test', '2026-01-01T00:00:00.000Z')`, full, i, strings.Repeat("0", 64)))
	}
	for round := 0; round < 40; round++ {
		body := []byte(fmt.Sprintf("содержимое раунда %d", round))
		var wg sync.WaitGroup
		var okErr error
		wg.Add(2)
		go func() { defer wg.Done(); _, okErr = s.Attach(ctx, good, "a.txt", "claude-a", bytes.NewReader(body)) }()
		go func() { defer wg.Done(); s.Attach(ctx, full, "a.txt", "claude-a", bytes.NewReader(body)) }()
		wg.Wait()
		store.Must(t, okErr)
		sum := sha256.Sum256(body)
		if _, err := os.Stat(filepath.Join(s.Files.Dir, hex.EncodeToString(sum[:]))); err != nil {
			t.Fatalf("раунд %d: файл принятого вложения удалён откатом соседа", round)
		}
	}
}

// Ревью: снимок базы цел, а вложения к нему не легли — ротация идёт,
// last_ok ставится, ошибка видна в статусе.
func TestBackupAttachFailureStillRotates(t *testing.T) {
	store.SkipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	s, _ := filesStore(t, 1024)
	ctx := context.Background()
	id := store.Mk(t, s, "x")
	_, err := s.Attach(ctx, id, "a.txt", "claude-a", strings.NewReader("abc"))
	store.Must(t, err)
	dir := t.TempDir()
	b := store.NewBackups(s, dir, 2)
	for i := 0; i < 3; i++ {
		b.Now = func() time.Time { return time.Date(2026, 1, 1+i, 3, 0, 0, 0, time.UTC) }
		// Каталог файлов снимка занят обычным файлом — ссылки лечь не могут.
		name := store.BackupPrefix + b.Now().Format(store.BackupStamp) + store.BackupSuffix
		store.Must(t, os.WriteFile(filepath.Join(dir, store.FilesDir(name)), []byte("x"), 0o640))
		st, err := b.Run(ctx)
		if err == nil || st.OK || st.AttachError == "" || st.LastOK == "" || st.Tasks == nil {
			t.Fatalf("снимок %d: err=%v status=%+v", i, err, st)
		}
		if ru := st.In(i18n.LangRU); ru.AttachError != i18n.Tr(i18n.LangRU, "err.backup.attachments") || ru.Error != ru.AttachError {
			t.Fatalf("ошибка вложений по-русски: %+v", ru)
		}
	}
	names, _ := b.List()
	if len(names) != 2 {
		t.Fatalf("ротация при ошибке вложений не прошла: %v", names)
	}
}
