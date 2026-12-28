package web

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/intake"
)

// Импорт по HTTP: кто может, формат запроса, предел размера и то, что чужой текст не исполняется.

type importCall struct {
	path, bearer, filename string
	cookie                 *http.Cookie
	noHeader               bool
	options                map[string]any
	data                   []byte
}

func (c importCall) do(t *testing.T, srv *httptest.Server) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	o, _ := json.Marshal(c.options)
	w.WriteField("options", string(o))
	if c.filename == "" {
		c.filename = "import.csv"
	}
	f, _ := w.CreateFormFile("file", c.filename)
	f.Write(c.data)
	w.Close()
	req, _ := http.NewRequest("POST", srv.URL+c.path, &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if !c.noHeader {
		req.Header.Set("X-Doska-Import", "1")
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func importOptions(key string) map[string]any {
	return map[string]any{"target": map[string]any{"new": true, "key": key, "name": "Imported " + key}, "keep_numbers": true, "create_labels": true}
}

const evil = `<script>alert(1)</script>`

func TestImportHTTPAccess(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	data := []byte("Summary\nOne\n")
	if code, out := asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra", "author": "bot-imp"}); code != 201 {
		t.Fatal(code, string(out))
	}
	agent := issueToken(t, admin, userByAuthor(t, admin, "bot-imp").ID)

	admin.want(t, "POST", "/api/v1/users", map[string]any{"username": "ada", "password": "ada-password-1", "role": "admin"}, 201)
	human := issueToken(t, admin, userByAuthor(t, admin, "ada").ID)
	if code, out := (importCall{path: "/api/v1/imports/preview", data: data, options: importOptions("x"), bearer: human.Token}).do(t, srv); code != 200 {
		t.Error("личный токен администратора:", code, string(out))
	}

	for _, path := range []string{"/api/v1/imports/analyze", "/api/v1/imports/preview", "/api/v1/imports", "/api/imports"} {
		for name, c := range map[string]importCall{
			"общий токен":  {bearer: usersToken},
			"токен агента": {bearer: agent.Token},
		} {
			c.path, c.data, c.options = path, data, importOptions("x")
			if code, out := c.do(t, srv); code != http.StatusForbidden {
				t.Errorf("%s %s: %d %s", name, path, code, out)
			}
		}
		if code, _ := (importCall{path: path, data: data, options: importOptions("x")}).do(t, srv); code != http.StatusUnauthorized {
			t.Errorf("без входа %s: %d", path, code)
		}
	}
	ok := importCall{path: "/api/v1/imports/preview", data: data, options: importOptions("x"), cookie: admin.cookie}
	if code, out := ok.do(t, srv); code != 200 {
		t.Fatal(code, string(out))
	}
	ok.cookie, ok.bearer, ok.noHeader = admin.cookie, "", true
	if code, _ := ok.do(t, srv); code != http.StatusUnsupportedMediaType {
		t.Error("без своего заголовка:", code)
	}
	big := importCall{path: "/api/v1/imports/analyze", cookie: admin.cookie, options: importOptions("x"),
		data: []byte("Summary\n" + strings.Repeat("a", intake.MaxBytes))}
	if code, out := big.do(t, srv); code != 400 || !strings.Contains(string(out), "20 MB") {
		t.Error("размер:", code, string(out))
	}
	admin.want(t, "GET", "/settings/import", nil, 200)
}

func TestImportedTextIsNotExecuted(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	admin.want(t, "POST", "/api/tasks", map[string]any{"title": "native", "project": "infra"}, 201)
	wiki := "h1. " + evil + "\n[y|javascript:alert(2)] #1 {code}" + evil + "{code}"
	data := []byte("Summary,Description,Labels,Reporter,Status,Comment\n" +
		strings.Join([]string{q("t " + evil), q("d " + evil + ` [x](javascript:alert(1)) #1`), q(evil), q(evil), "Backlog",
			q("02/Jan/26 10:00;" + evil + ";" + wiki)}, ",") + "\n")
	c := importCall{path: "/api/v1/imports/preview", cookie: admin.cookie, data: data, options: importOptions("xss"), filename: evil + ".csv"}
	code, out := c.do(t, srv)
	if code != 200 {
		t.Fatal(code, string(out))
	}
	var p struct {
		Fingerprint string `json:"fingerprint"`
		First       []struct {
			Key string `json:"key"`
		} `json:"first"`
	}
	json.Unmarshal(out, &p)
	c.options["text_format"] = "jira"
	code, out = c.do(t, srv)
	json.Unmarshal(out, &p)
	c.options["fingerprint"] = p.Fingerprint
	c.path = "/api/v1/imports"
	if code, out = c.do(t, srv); code != 201 {
		t.Fatal(code, string(out))
	}
	bad := regexp.MustCompile(`<script>alert|href="javascript:`)
	for _, path := range []string{"/browse/" + p.First[0].Key, "/backlog?project=xss", "/?project=xss", "/settings/workspace", "/activity"} {
		page := string(admin.want(t, "GET", path, nil, 200))
		if bad.MatchString(page) {
			t.Errorf("%s: чужой текст как разметка", path)
		}
		if strings.HasPrefix(path, "/browse/") && regexp.MustCompile(`href="/browse/INF-1"[^>]*>INF-1 native`).MatchString(page) {
			t.Errorf("%s: «#1» из файла стал ссылкой на чужую задачу", path)
		}
		if strings.Contains(page, evil+".csv") {
			t.Errorf("%s: имя файла на странице", path)
		}
	}
}
