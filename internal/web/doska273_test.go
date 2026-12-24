package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// brokenBoard — доска без одной таблицы: любое её чтение даёт сырую ошибку базы с её именем.
func brokenBoard(t *testing.T, table string) (*store.Store, *httptest.Server) {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	if _, err := st.DB.ExecContext(context.Background(), "ALTER TABLE "+table+" RENAME TO "+table+"_gone"); err != nil {
		t.Fatal(err)
	}
	return st, srv
}

func TestInternalErrorIsNeutral(t *testing.T) {
	_, srv := brokenBoard(t, "labels")
	_, pages := brokenBoard(t, "saved_filters")
	get := func(srv *httptest.Server, path, lang string) string {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("%s: %d: %s", path, resp.StatusCode, b)
		}
		return string(b)
	}
	for _, c := range []struct {
		srv         *httptest.Server
		path, table string
	}{{srv, "/api/v1/labels", "labels"}, {pages, "/search", "saved_filters"}} {
		for lang, want := range map[string]string{"en": "internal error", "ru": "внутренняя ошибка"} {
			logs := captureLog(t)
			body := get(c.srv, c.path, lang)
			if !strings.Contains(body, want) || strings.Contains(body, c.table) {
				t.Errorf("%s %s: %s", c.path, lang, body)
			}
			if n := strings.Count(logs.String(), c.table); n != 1 {
				t.Errorf("%s: подробность в журнале %d раз: %s", c.path, n, logs)
			}
		}
	}

	for lang, want := range map[string]string{"en": "internal error", "ru": "внутренняя ошибка"} {
		logs := captureLog(t)
		txt, isErr := toolText(t, mcpCall(t, pages, "tools/call", map[string]any{"name": "search_tasks", "arguments": map[string]any{"filter": "x", "lang": lang}}))
		if !isErr || txt != want {
			t.Errorf("MCP %s: %v %q", lang, isErr, txt)
		}
		if n := strings.Count(logs.String(), "saved_filters"); n != 1 || !strings.Contains(logs.String(), "MCP search_tasks") {
			t.Errorf("MCP: журнал: %s", logs)
		}
	}
}

func TestAbandonedRequestIsNotLogged(t *testing.T) {
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	late, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	req := httptest.NewRequest("GET", "/", nil)
	for name, c := range map[string]struct {
		ctx    context.Context
		err    error
		logged bool
	}{
		"оборван клиентом": {gone, context.Canceled, false},
		"срок сервера":     {late, context.DeadlineExceeded, true},
		"настоящий сбой":   {context.Background(), errors.New("boom"), true},
		"сбой при обрыве":  {gone, errors.New("boom"), true},
	} {
		logs := captureLog(t)
		logAccessFailure(req.WithContext(c.ctx), "claude-a", c.err)
		if got := logs.String() != ""; got != c.logged {
			t.Errorf("%s: журнал %q", name, logs)
		}
	}

	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	logs := captureLog(t)
	service.New(st).Permissions().Can(gone, 1, "browse", "infra")
	if logs.String() != "" {
		t.Errorf("права при обрыве: %s", logs)
	}
}

// Превышение размера тела — не сбой: текст остаётся.
func TestOversizedBodyKeepsItsText(t *testing.T) {
	err := &http.MaxBytesError{Limit: 1}
	if got := i18n.ErrText("ru", err); got != err.Error() {
		t.Errorf("%q", got)
	}
}
