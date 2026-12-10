package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// getNoFollow — GET без перехода по редиректу: смотрим сам ответ.
func getNoFollow(t *testing.T, srv *httptest.Server, tok, path string, cookies ...*http.Cookie) (*http.Response, string) {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// DOSKA-171: старый /settings ведёт на страницу проекта (последнего, иначе первого неархивного),
// ?wf= — на Workspace; страницы отдают секции в устойчивом порядке.
func TestSettingsRoutesDOSKA171(t *testing.T) {
	srv, tok := i18nServer(t)

	resp, _ := getNoFollow(t, srv, tok, "/settings")
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/settings/projects/") {
		t.Fatalf("/settings: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	first := resp.Header.Get("Location")

	resp, _ = getNoFollow(t, srv, tok, "/settings", &http.Cookie{Name: settingsProjectCookie, Value: "infra"})
	if got := resp.Header.Get("Location"); got != "/settings/projects/infra" {
		t.Fatalf("последний проект из куки: %q (первый — %q)", got, first)
	}
	resp, _ = getNoFollow(t, srv, tok, "/settings", &http.Cookie{Name: settingsProjectCookie, Value: "нет-такого"})
	if got := resp.Header.Get("Location"); got != first {
		t.Fatalf("неизвестный проект в куке: %q, ждали %q", got, first)
	}
	resp, _ = getNoFollow(t, srv, tok, "/settings?wf=2")
	if got := resp.Header.Get("Location"); got != "/settings/workspace?wf=2" {
		t.Fatalf("?wf= : %q", got)
	}

	resp, body := getNoFollow(t, srv, tok, "/settings/projects/infra")
	if resp.StatusCode != 200 {
		t.Fatalf("страница проекта: %d", resp.StatusCode)
	}
	last := -1
	for _, id := range []string{`id="general"`, `id="workflow"`, `id="board"`, `id="checklists"`, `id="links"`} {
		i := strings.Index(body, id)
		if i < 0 || i < last {
			t.Fatalf("секция %s пропала или не по порядку", id)
		}
		last = i
	}
	if n := strings.Count(body, `data-project-pick`); n != 1 {
		t.Fatalf("выбор проекта встречается %d раз, нужен один", n)
	}
	var ck bool
	for _, c := range resp.Cookies() {
		ck = ck || c.Name == settingsProjectCookie && c.Value == "infra"
	}
	if !ck {
		t.Fatal("страница проекта не запомнила проект")
	}
	if resp, _ = getNoFollow(t, srv, tok, "/settings/projects/nope"); resp.StatusCode != 404 {
		t.Fatalf("неизвестный проект: %d", resp.StatusCode)
	}

	resp, body = getNoFollow(t, srv, tok, "/settings/workspace")
	if resp.StatusCode != 200 || !strings.Contains(body, `id="workflows"`) || !strings.Contains(body, `id="labels"`) || !strings.Contains(body, `id="log"`) {
		t.Fatalf("workspace: %d", resp.StatusCode)
	}
	if strings.Contains(body, "data-project-pick") {
		t.Fatal("в Workspace нет выбора проекта")
	}
}
