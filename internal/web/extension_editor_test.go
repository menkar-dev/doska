package web

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/extdev"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/store"
)

type edFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

func edFiles(version, rule, tests string) []edFile {
	return []edFile{
		{"manifest.json", `{"id":"note","name":"Note","version":"` + version + `","api":1}`},
		{"main.lua", "doska.rule.status(function(e)\n" + rule + "\nend)"},
		{"tests/rule.lua", tests},
	}
}

const (
	edRefuse = `return doska.refuse("no " .. e.to.key)`
	edCase   = `test("refused", { from = "in_progress", to = "review", want = "refuse", text = "no review" })`
)

func (e *extEnv) save(t *testing.T, files []edFile, isNew bool, code int) string {
	t.Helper()
	return string(e.owner.want(t, "POST", "/api/v1/extensions/note/versions", map[string]any{"files": files, "new": isNew}, code))
}

func (e *extEnv) seq(t *testing.T, version string) string {
	return strconv.Itoa(e.count(t, `SELECT seq FROM extension_versions WHERE extension = 'note' AND version = ?`, version))
}

func TestSavedVersionWaitsToBeInstalled(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "x")
	e.save(t, edFiles("1.0.0", edRefuse, edCase), true, 201)
	e.save(t, edFiles("1.0.0", edRefuse, edCase), true, 409) // the id is taken
	if page := string(e.owner.want(t, "GET", "/settings/workspace", nil, 200)); !strings.Contains(page, "Not installed") || !strings.Contains(page, "/settings/extensions/note") {
		t.Error("a saved rule is not in the list")
	}
	// it is nowhere a project could turn it on
	e.owner.want(t, "PUT", "/api/v1/projects/infra/extensions/note", map[string]any{"on": true}, 404)
	if got := string(e.owner.want(t, "GET", "/api/v1/projects/infra/extensions", nil, 200)); strings.Contains(got, "note") {
		t.Errorf("a project is offered what is not installed: %s", got)
	}

	e.owner.want(t, "PUT", "/api/v1/extensions/note", map[string]any{"version": e.seq(t, "1.0.0")}, 200)
	e.use(t, "note", "infra", false)
	if got := e.move(t, id, "in_progress", false, 400); !strings.Contains(got, "no in_progress") {
		t.Errorf("installed: %s", got)
	}

	// the next one changes nothing until it is installed
	e.save(t, edFiles("1.0.0", `return`, edCase), false, 409)
	e.save(t, edFiles("1.1.0", `return`, edCase), false, 201)
	e.save(t, edFiles("1.1.0", `return`, edCase), false, 201)
	if n := e.count(t, `SELECT COUNT(*) FROM extension_versions`); n != 2 {
		t.Errorf("the same files saved twice: %d versions", n)
	}
	e.move(t, id, "in_progress", false, 400)
	var d struct {
		Version  string
		Versions []struct {
			Version        string
			Current, Newer bool
		}
	}
	store.Must(t, json.Unmarshal(e.owner.want(t, "GET", "/api/v1/extensions/note", nil, 200), &d))
	if d.Version != "1.0.0" || len(d.Versions) != 2 || !d.Versions[0].Newer || d.Versions[0].Current || !d.Versions[1].Current {
		t.Errorf("%+v", d)
	}
	e.owner.want(t, "PUT", "/api/v1/extensions/note", map[string]any{"version": e.seq(t, "1.1.0")}, 200)
	e.move(t, id, "in_progress", false, 200)
	e.owner.want(t, "PUT", "/api/v1/extensions/note", map[string]any{"version": e.seq(t, "1.0.0")}, 200)
	e.move(t, id, "review", false, 400)

	// the tests are kept with the code, and the package without them is the same package
	if got := string(e.owner.want(t, "GET", "/api/v1/extensions/note/versions/"+e.seq(t, "1.0.0"), nil, 200)); !strings.Contains(got, "tests/rule.lua") {
		t.Errorf("the source: %s", got)
	}
	e.owner.want(t, "GET", "/api/v1/extensions/note/versions/999", nil, 404)

	for name, files := range map[string][]edFile{
		"does not load": edFiles("1.2.0", "x = = 1", ""),
		"another id":    append(edFiles("1.2.0", "return", "")[1:], edFile{"manifest.json", `{"id":"other","name":"N","version":"1.2.0","api":1}`}),
		"a file twice":  append(edFiles("1.2.0", "return", ""), edFile{"Main.lua", ""}),
		"not allowed":   append(edFiles("1.2.0", "return", ""), edFile{"../x.lua", ""}),
		"too big":       append(edFiles("1.2.0", "return", ""), edFile{"README.md", strings.Repeat("x", 1<<20)}),
	} {
		if got := e.save(t, files, false, 400); !strings.Contains(got, `"error"`) {
			t.Errorf("%s: %s", name, got)
		}
	}
	e.owner.want(t, "DELETE", "/api/v1/extensions/note", nil, 200)
}

func TestEditorChecksAndRunsTests(t *testing.T) {
	e := newExtEnv(t)
	post := func(what string, files []edFile) string {
		t.Helper()
		return string(e.owner.want(t, "POST", "/api/v1/extensions/"+what, map[string]any{"files": files}, 200))
	}
	if got := post("check", edFiles("1", edRefuse, edCase)); got != `{"problems":[]}`+"\n" && got != `{"problems":[]}` {
		t.Errorf("no mistakes: %s", got)
	}
	if got := post("check", edFiles("1", "x = = 1", edCase)); !strings.Contains(got, `"file":"main.lua","line":2,"column":5`) {
		t.Errorf("a mistake: %s", got)
	}
	if got := post("test", edFiles("1", edRefuse, edCase)); !strings.Contains(got, `"passed":1`) || !strings.Contains(got, `"text":"no review"`) {
		t.Errorf("tests: %s", got)
	}
	if got := post("test", edFiles("1", "return", edCase)); !strings.Contains(got, `"passed":0`) || !strings.Contains(got, `"want_text":"no review"`) {
		t.Errorf("a failed test: %s", got)
	}
	if got := post("test", edFiles("1", "return", "")); !strings.Contains(got, `"problem":{"text":"there are no tests`) {
		t.Errorf("no tests: %s", got)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM extensions`); n != 0 {
		t.Errorf("a check stored %d extensions", n)
	}
}

// Code that does not end is cut by the limit, and the board goes on writing meanwhile.
func TestHangingTestsDoNotHoldTheBoard(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "x")
	done := make(chan string, 1)
	go func() {
		_, out := e.owner.do(t, "POST", "/api/v1/extensions/test", map[string]any{"files": edFiles("1", "return", `while true do end`)})
		done <- string(out)
	}()
	for start := time.Now(); time.Since(start) < 10*time.Second; {
		e.owner.want(t, "PATCH", "/api/v1/issues/"+strconv.FormatInt(id, 10), map[string]any{"title": time.Now().String()}, 200)
		select {
		case out := <-done:
			if !strings.Contains(out, `"problem":{`) {
				t.Errorf("a hanging test: %s", out)
			}
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Error("the run did not end")
}

func TestOnlyAPersonWhoAdministersTheBoardEdits(t *testing.T) {
	e := newExtEnv(t)
	files := map[string]any{"files": edFiles("1.0.0", edRefuse, edCase), "new": true}
	calls := []string{"/api/v1/extensions/note/versions", "/api/v1/extensions/check", "/api/v1/extensions/test"}
	for name, role := range map[string]string{"lead": "administrator", "mem": "developer"} {
		e.owner.want(t, "POST", "/api/v1/users", map[string]any{"username": name, "name": name, "password": "user-password-1"}, 201)
		setRole(t, e.owner, "infra", int64(e.count(t, `SELECT id FROM users WHERE username = ?`, name)), role)
		setRole(t, e.owner, "other", int64(e.count(t, `SELECT id FROM users WHERE username = ?`, name)), "")
	}
	lead, mem := mustLogin(t, e.srv, "lead", "user-password-1"), mustLogin(t, e.srv, "mem", "user-password-1")
	for _, at := range calls {
		lead.want(t, "POST", at, files, 403)
		mem.want(t, "POST", at, files, 403)
		if code, got := asAgent(t, e.srv, "POST", at, files); code != 403 {
			t.Errorf("the shared token at %s: %d %s", at, code, got)
		}
	}
	lead.want(t, "GET", "/settings/new-rule", nil, 403)

	// a project administrator reads what is installed, and only the code of it
	e.save(t, edFiles("1.0.0", edRefuse, edCase), true, 201)
	lead.want(t, "GET", "/settings/extensions/note", nil, 404)
	seq := e.seq(t, "1.0.0")
	e.owner.want(t, "PUT", "/api/v1/extensions/note", map[string]any{"version": seq}, 200)
	e.use(t, "note", "other", false)
	page := string(lead.want(t, "GET", "/settings/extensions/note", nil, 200))
	if !strings.Contains(page, "doska.refuse") || strings.Contains(page, "data-edit>") || strings.Contains(page, "data-lua-save") || strings.Contains(page, "projects/other") {
		t.Error("the page of a reader")
	}
	if got := string(lead.want(t, "GET", "/api/v1/extensions/note", nil, 200)); strings.Contains(got, "other") {
		t.Errorf("a reader sees the projects of others: %s", got)
	}
	lead.want(t, "GET", "/api/v1/extensions/note/versions/"+seq, nil, 200)
	lead.want(t, "GET", "/api/v1/extension-api", nil, 200)
	for _, at := range []string{"/settings/extensions/note", "/api/v1/extensions/note", "/api/v1/extensions/note/versions/" + seq, "/api/v1/extension-api"} {
		mem.want(t, "GET", at, nil, 403)
	}
}

func TestEditorDataIsTheDescriptionAndTheBoard(t *testing.T) {
	e := newExtEnv(t)
	e.owner.want(t, "POST", "/api/v1/labels", map[string]any{"key": "urgent", "name": "Urgent"}, 201)
	var got struct {
		luaapi.Editor
		Statuses, TestStatuses []struct{ Key string }
		Labels                 []struct{ Key string }
	}
	raw := e.owner.want(t, "GET", "/api/v1/extension-api", nil, 200)
	store.Must(t, json.Unmarshal(bytes.ReplaceAll(raw, []byte(`"test_statuses"`), []byte(`"TestStatuses"`)), &got))
	if want := luaapi.ForEditor(); !reflect.DeepEqual(got.Editor, want) {
		t.Errorf("the editor is sent something else than the description:\n%+v\n%+v", got.Editor, want)
	}
	if len(got.Statuses) == 0 || len(got.TestStatuses) != len(extdev.StandardStatuses) || len(got.Labels) != 1 || got.Labels[0].Key != "urgent" {
		t.Errorf("values of the board: %+v %+v %+v", got.Statuses, got.TestStatuses, got.Labels)
	}
}

// The built file is the one that editor/build.sh recorded, from the sources that lie next to it.
func TestEditorScriptIsAsBuilt(t *testing.T) {
	f, err := os.Open("editor/SHA256SUMS")
	store.Must(t, err)
	defer f.Close()
	n := 0
	for sc := bufio.NewScanner(f); sc.Scan(); n++ {
		sum, name, _ := strings.Cut(sc.Text(), "  ")
		b, err := os.ReadFile(filepath.Join("editor", filepath.FromSlash(name)))
		store.Must(t, err)
		if !strings.HasSuffix(name, "codemirror.js") {
			b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		}
		if got := sha256.Sum256(b); hex.EncodeToString(got[:]) != sum {
			t.Errorf("%s is not what was built: run editor/build.sh", name)
		}
	}
	if n != 4 {
		t.Errorf("%d files in SHA256SUMS", n)
	}
	srv, _ := usersServer(t)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	page := string(owner.want(t, "GET", "/settings/workspace", nil, 200))
	if strings.Contains(page, "vendor/codemirror") {
		t.Error("another page loads the editor")
	}
	js := string(owner.want(t, "GET", editorScript, nil, 200))
	if !strings.Contains(js[:3000], "MIT License") || !strings.Contains(js[:3000], "Marijn Haverbeke") {
		t.Error("the licence is not in the file")
	}
	for _, bad := range []string{"new Function(", "eval("} {
		if strings.Contains(js, bad) {
			t.Errorf("the policy of the board does not allow %s", bad)
		}
	}
}
