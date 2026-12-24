//go:build pg && !ui

package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// importScenario наполняет доску на SQLite записью через REST: задачи, связи, спринт, журнал,
// уведомления, работы, чеклисты, релиз, сохранённый фильтр, правка комментария.
func importScenario(t *testing.T, srv *httptest.Server, day *time.Time) {
	t.Helper()
	var a, b, c service.TaskDTO
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Первая", "description": "Ёж — «кавычки» и 'апостроф'; 100% _подчёркнуто_\nвторая строка", "project": "infra", "estimate": 3, "priority": 1, "tags": []string{"x"}, "create_labels": true, "author": "claude-dev"}, 201), &a)
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Вторая", "project": "infra", "estimate": 2, "blocked_by": []int64{a.ID}, "due": "2026-12-20", "author": "claude-dev"}, 201), &b)
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Третья @claude-qa", "project": "infra", "estimate": 5, "author": "claude-dev"}, 201), &c)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Other project", "project": "alpha", "author": "claude-qa"}, 201)

	var sp struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "S1", "goal": "g", "start_date": "2026-12-01", "end_date": "2026-12-10", "author": "claude-dev"}, 201), &sp)
	call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"sprint": fmt.Sprint(sp.ID), "author": "claude-dev"}, 200)
	call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", c.ID), map[string]any{"sprint": fmt.Sprint(sp.ID), "author": "claude-dev"}, 200)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/start", sp.ID), map[string]any{"author": "claude-dev"}, 200)

	*day = day.Add(24 * time.Hour)
	call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"status": "in_progress", "assignee": "claude-dev", "comment": "взял", "author": "claude-dev"}, 200)
	var cm struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/comments", a.ID), map[string]any{"text": "готово, @claude-review", "author": "claude-dev"}, 201), &cm)
	call(t, srv, "PATCH", fmt.Sprintf("/api/comments/%d", cm.ID), map[string]any{"text": "готово, @claude-review и @claude-qa", "author": "claude-dev"}, 200)
	call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/links", b.ID), map[string]any{"type": "relates_to", "to": c.ID, "author": "claude-dev"}, 200)
	call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/worklog", a.ID), map[string]any{"time": "1h 30m", "comment": "день", "author": "claude-dev"}, 201)
	call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/watch", c.ID), map[string]any{"author": "claude-qa"}, 200)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	call(t, srv, "POST", "/api/filters", map[string]any{"name": "Мои", "jql": "assignee = claude-dev", "author": "claude-dev"}, 201)
	call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "release_date": "2026-12-31", "author": "claude-dev"}, 201)

	*day = day.Add(24 * time.Hour)
	call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{a.ID, b.ID}, "priority": "P2", "author": "claude-dev"}, 200)
	call(t, srv, "PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"status": "done", "author": "claude-dev"}, 200)
	*day = day.Add(24 * time.Hour)
	call(t, srv, "POST", fmt.Sprintf("/api/sprints/%d/complete", sp.ID), map[string]any{"move_to": "backlog", "author": "claude-dev"}, 200)
	// Последний спринт удалён: его номер в SQLite выдаётся заново, и Postgres обязан продолжить так же.
	var gone struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"name": "S2", "author": "claude-dev"}, 201), &gone)
	call(t, srv, "DELETE", fmt.Sprintf("/api/sprints/%d", gone.ID), map[string]any{"author": "claude-dev"}, 200)
	call(t, srv, "DELETE", fmt.Sprintf("/api/comments/%d", cm.ID), map[string]any{"author": "claude-dev"}, 200)
}

var importReads = []string{
	"/api/tasks", "/api/tasks?project=alpha", "/api/tasks/1", "/api/tasks/2", "/api/tasks/3", "/api/tasks/4",
	"/api/tasks/1/comments", "/api/tasks/1/events", "/api/tasks/1/worklog", "/api/tasks/3/watchers", "/api/comments/3/history",
	"/api/summary", "/api/meta", "/api/fields", "/api/activity", "/api/roadmap?project=infra", "/api/notifications?who=claude-qa",
	"/api/notifications?who=claude-review", "/api/sprints", "/api/sprints/1", "/api/reports/burndown?sprint=1",
	"/api/reports/velocity", "/api/reports/flow", "/api/reports/releases?project=infra", "/api/dashboard", "/api/status",
	"/api/tasks?q=%D0%BF%D0%B5%D1%80%D0%B2", "/api/search?jql=assignee+%3D+claude-dev", "/api/filters", "/api/projects",
	"/api/projects/infra/workflow", "/api/projects/alpha/checklists", "/api/projects/infra/versions", "/api/workflows",
	"/api/statuses", "/api/labels", "/api/audit", "/api/users",
}

func readAll(t *testing.T, srv *httptest.Server) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, p := range importReads {
		resp, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		out[p] = fmt.Sprintf("%d %s", resp.StatusCode, body)
	}
	return out
}

func serve(t *testing.T, st *store.Store, day *time.Time) *httptest.Server {
	t.Helper()
	st.Now = func() time.Time { return *day }
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// Перенос SQLite → Postgres: доска на Postgres отвечает на чтения так же, как на исходном файле,
// и продолжает нумерацию; пробный прогон цель не меняет; сверка ловит правку после переноса.
func TestImportSQLiteBoardAnswersTheSame(t *testing.T) {
	ctx := context.Background()
	raw := store.PgAdminURL(t)
	tpl, admin, err := store.PgTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	name := store.PgRandName("tb_e_")
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name+` TEMPLATE `+tpl); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+name+` WITH (FORCE)`) })
	pgURL := store.PgDBURL(raw, name)

	path := filepath.Join(t.TempDir(), "board.db")
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	lite, err := store.OpenStore(path, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lite.Close() })
	store.FreeStandardWorkflow(t, lite)
	for _, k := range []string{"infra", "alpha"} {
		if _, err := lite.CreateProject(ctx, store.ProjectInput{Key: k, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	importScenario(t, serve(t, lite, &day), &day)
	lite.Close()

	count := func(q string) (n int) {
		t.Helper()
		db, err := sql.Open("pgx", pgURL)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	rep, err := store.ImportSQLite(ctx, path, pgURL, store.ImportOptions{DryRun: true})
	if err != nil || rep.Committed {
		t.Fatalf("пробный прогон: %v, записано=%v", err, rep != nil && rep.Committed)
	}
	if n := count(`SELECT count(*) FROM tasks`) + count(`SELECT count(*) FROM projects`); n != 0 {
		t.Fatalf("пробный прогон оставил в цели %d строк", n)
	}
	if n := count(`SELECT count(*) FROM pg_trigger WHERE NOT tgisinternal AND tgenabled = 'D'`); n != 0 {
		t.Fatalf("пробный прогон оставил выключенными %d триггеров", n)
	}

	rep, err = store.ImportSQLite(ctx, path, pgURL, store.ImportOptions{})
	if err != nil || !rep.Committed {
		t.Fatalf("перенос: %v", err)
	}
	if len(rep.Tables) < 25 {
		t.Fatalf("в отчёте %d таблиц", len(rep.Tables))
	}
	if n := count(`SELECT count(*) FROM pg_trigger WHERE NOT tgisinternal AND tgenabled = 'D'`); n != 0 {
		t.Fatalf("перенос оставил выключенными %d триггеров", n)
	}
	if _, err := store.VerifySQLite(ctx, path, pgURL); err != nil {
		t.Fatalf("сверка после переноса: %v", err)
	}

	lite, err = store.OpenStore(path, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lite.Close() })
	pg, err := store.OpenPG(pgURL, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.Close() })
	liteSrv, pgSrv := serve(t, lite, &day), serve(t, pg, &day)
	want, got := readAll(t, liteSrv), readAll(t, pgSrv)
	ok := 0
	for _, p := range importReads {
		if want[p] != got[p] {
			t.Errorf("%s:\n SQLite   %s\n Postgres %s", p, want[p], got[p])
		}
		if want[p][:3] == "200" {
			ok++
		}
	}
	if ok != len(importReads) {
		t.Errorf("из %d чтений 200 ответили %d — сценарий сверяет отказы, а не данные", len(importReads), ok)
	}

	// Запись после переноса: номер продолжает ряд источника, а не начинается с начала.
	var next, liteNext service.TaskDTO
	json.Unmarshal(call(t, pgSrv, "POST", "/api/tasks", map[string]any{"title": "После переноса", "project": "infra", "author": "claude-dev"}, 201), &next)
	json.Unmarshal(call(t, liteSrv, "POST", "/api/tasks", map[string]any{"title": "После переноса", "project": "infra", "author": "claude-dev"}, 201), &liteNext)
	if next.ID != liteNext.ID || next.Key != liteNext.Key {
		t.Errorf("новая задача: Postgres #%d %s, SQLite #%d %s", next.ID, next.Key, liteNext.ID, liteNext.Key)
	}
	call(t, pgSrv, "POST", fmt.Sprintf("/api/tasks/%d/comments", next.ID), map[string]any{"text": "@claude-qa глянь", "author": "claude-dev"}, 201)
	lite.Close()
	pg.Close()

	// Базы разошлись: сверка это видит, перенос поверх задач без явного согласия отказывает.
	rep, err = store.VerifySQLite(ctx, path, pgURL)
	if !errors.Is(err, store.ErrImportMismatch) || rep == nil || rep.OK() {
		t.Fatalf("сверка разошедшихся баз: %v", err)
	}
	if _, err := store.ImportSQLite(ctx, path, pgURL, store.ImportOptions{}); err == nil {
		t.Fatal("перенос поверх задач прошёл без -import-replace")
	}
	if rep, err := store.ImportSQLite(ctx, path, pgURL, store.ImportOptions{Replace: true}); err != nil || !rep.Committed {
		t.Fatalf("перенос с заменой: %v", err)
	}
	if _, err := store.VerifySQLite(ctx, path, pgURL); err != nil {
		t.Fatalf("сверка после замены: %v", err)
	}
}
